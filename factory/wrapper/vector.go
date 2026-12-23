package wrapper

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/killboundary"
)

// linesProgram is a copy of the VRL program of the lines remap in
// deploy/vector/vector.yaml: it parses JSON, Rails and logfmt lines. A
// test makes sure that the two copies are the same.
//
//go:embed vector_lines.vrl
var linesProgram string

// vectorStopWait is the longest time that the end waits for Vector to
// read and send what it has and exit. Then the wrapper kills it.
const vectorStopWait = 10 * time.Second

// fileReadWait is the time that the end gives Vector to read the last
// lines of the files before the stop signal. When the file source of
// Vector (0.63.0) finds no new line, it waits up to 2.048 s. Then it reads
// again. The stop signal ends this wait with no last read.
const fileReadWait = 2500 * time.Millisecond

// logsCallWait is the longest time of one logs call, with its tries.
const logsCallWait = 5 * time.Second

// The Vector step of a preemption's end has no fileReadWait. Its stop
// and its logs call fit in the time that the halt has after its other
// waits (haltInterruptWait, haltEndWait and dockerWait).
const (
	preemptVectorWait   = 1500 * time.Millisecond
	preemptLogsCallWait = 1 * time.Second
)

const keyCheckWait = 10 * time.Second

// The limit of what one Vector sends: at most 2 MB of Logs each second.
const (
	sendsPerSecond = 2
	batchBytes     = 1_000_000
)

// vectorFile is the part of Vector's configuration that the wrapper
// writes, as JSON.
type vectorFile struct {
	DataDir    string                    `json:"data_dir"`
	Sources    map[string]map[string]any `json:"sources"`
	Transforms map[string]map[string]any `json:"transforms"`
	Sinks      map[string]map[string]any `json:"sinks"`
}

// newVectorFile is the configuration of an Execution's Vector. It reads
// the output of each container of the machine (docker), and the files of
// task.Logs.Files in checkout. It sends each line as a Log, with the Run's
// fields, to the Project of task.Logs. When the checkout has files of an
// earlier Execution (continues), Vector reads them from their end. An
// earlier Execution sent their lines.
func newVectorFile(task dispatcherapi.Task, checkout, dataDir string, docker, continues bool) vectorFile {
	f := vectorFile{DataDir: dataDir, Sources: map[string]map[string]any{},
		Transforms: map[string]map[string]any{}, Sinks: map[string]map[string]any{}}
	var lines []string
	if docker {
		f.Sources["containers"] = map[string]any{"type": "docker_logs"}
		// When a container stops, Vector reads its last line again. Docker's
		// time, to the nanosecond, tells the copy apart from a line written
		// twice.
		f.Transforms["once"] = map[string]any{"type": "dedupe", "inputs": []string{"containers"},
			"fields": map[string]any{"match": []string{"container_id", "timestamp", "message"}}}
		lines = append(lines, "once")
	}
	if len(task.Logs.Files) > 0 {
		include := make([]string, len(task.Logs.Files))
		for i, file := range task.Logs.Files {
			include[i] = filepath.Join(checkout, file)
		}
		readFrom := "beginning"
		if continues {
			readFrom = "end"
		}
		// Two files with the same first lines have the same checksum, the
		// fingerprint that Vector uses by default: it would read only one.
		f.Sources["files"] = map[string]any{"type": "file", "include": include, "read_from": readFrom,
			"fingerprint": map[string]any{"strategy": "device_and_inode"}}
		// lines replaces the whole event, so the path relative to the
		// checkout goes past it in the event's metadata.
		f.Transforms["file_path"] = map[string]any{"type": "remap", "inputs": []string{"files"},
			"source": fmt.Sprintf("%%file = slice!(string!(.file), %d)\n", len(checkout)+1)}
		lines = append(lines, "file_path")
	}
	f.Transforms["lines"] = map[string]any{"type": "remap", "inputs": lines, "source": linesProgram}
	// drop_on_error: a Log that the mask cannot read does not go out.
	f.Transforms["run"] = map[string]any{"type": "remap", "inputs": []string{"lines"}, "source": runProgram(task),
		"drop_on_error": true}
	f.Sinks["solidtrace"] = map[string]any{"type": "http", "inputs": []string{"run"},
		"uri": logsURL(task), "method": "post",
		// The key is in the file as it is: Vector does not read the
		// environment for a value in its configuration (0.63.0).
		"auth":     map[string]any{"strategy": "bearer", "token": task.Logs.Key},
		"encoding": map[string]any{"codec": "json"}, "framing": map[string]any{"method": "newline_delimited"},
		// The Run Logs share EventStore's ingest with the Logs of production.
		// So one Vector sends at most sendsPerSecond requests of at most
		// batchBytes each second. When its Run writes more, Vector reads
		// the lines more slowly.
		"request": map[string]any{"headers": map[string]any{"Content-Type": "application/x-ndjson"},
			"rate_limit_num": sendsPerSecond, "rate_limit_duration_secs": 1},
		"batch":       map[string]any{"timeout_secs": 1, "max_bytes": batchBytes},
		"healthcheck": map[string]any{"enabled": false}}
	return f
}

func logsURL(task dispatcherapi.Task) string {
	return strings.TrimRight(task.IngestURL, "/") + "/api/logs"
}

// runProgram is the VRL program that masks the secrets of the task in each
// Log, and adds the Run's fields to it, and the file of a line from a file.
func runProgram(task dispatcherapi.Task) string {
	return maskProgram(maskedInLogs(task)) +
		".run_id = " + vrlString(task.RunID) + "\n" +
		".execution_id = " + vrlString(task.ExecutionID) + "\n" +
		".repository = " + vrlString(task.Repository) + "\n" +
		".branch = " + vrlString(task.Branch) + "\n" +
		"if %file != null {\n  .file = %file\n  .service = \"file\"\n  del(.container)\n}\n"
}

// maskedInLogs are the values that the Run Logs and the texts of Artifacts
// mask: the Run secrets, and the tokens that the agent's processes can write
// there. The harness gives the account token to each process that the agent
// starts.
func maskedInLogs(task dispatcherapi.Task) []string {
	values := append(slices.Clone(task.Secrets), task.AccountToken, task.ForgeToken)
	if task.MCP != nil {
		values = append(values, task.MCP.Token)
	}
	if task.DevEnvironmentToken != nil {
		values = append(values, task.DevEnvironmentToken.Token)
	}
	return values
}

// maskProgram does in each key, string and number of a Log what the
// wrapper's mask does.
func maskProgram(secrets []string) string {
	secrets = slices.DeleteFunc(slices.Clone(secrets), func(s string) bool { return s == "" })
	if len(secrets) == 0 {
		return ""
	}
	slices.Sort(secrets)
	secrets = slices.Compact(secrets)
	// A secret that has another secret in it goes first.
	slices.SortFunc(secrets, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	var replace strings.Builder
	for _, s := range secrets {
		fmt.Fprintf(&replace, "  text = replace(text, %s, %s)\n", vrlString(s), vrlString(strings.Repeat("*", len(s))))
	}
	return ". = map_keys(., recursive: true) -> |key| {\n  text = key\n" + replace.String() + "  text\n}\n" +
		". = map_values(., recursive: true) -> |value| {\n" +
		"  if is_string(value) || is_integer(value) || is_float(value) {\n" +
		"  text = to_string!(value)\n" + replace.String() +
		// A number with no secret in it stays a number.
		"  if is_string(value) || text != to_string!(value) { text } else { value }\n" +
		"  } else {\n  value\n  }\n}\n"
}

// vrlString is s as a VRL string. VRL reads {{ in a string as a template,
// so { gets a backslash too.
func vrlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\' || r == '{':
			b.WriteByte('\\')
			b.WriteRune(r)
		case unicode.IsControl(r):
			fmt.Fprintf(&b, `\u{%x}`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// vector is the Vector process that sends an Execution's Run Logs.
type vector struct {
	cmd     *exec.Cmd
	cgroup  killBoundary
	stderr  tail
	dropped droppedRequests
	// claimed is set one time: by the stop, or by an exit before the stop.
	claimed atomic.Bool
	// done closes when Vector has exited, after the logs event of an exit
	// before the stop.
	done chan struct{}
}

// startLogs starts the Vector that sends the Execution's Run Logs, after
// the checkout and before the setup command. continues is true when the
// checkout has files of an earlier Execution of the Run. A Log failure
// never fails the Execution: a logs_not_sent Run event gives the reason.
func (e *execution) startLogs(environ []string, continues bool) {
	if e.task.Logs == nil {
		return
	}
	if err := e.startVector(environ, continues); err != nil {
		fmt.Fprintln(e.log, "wrapper: the Run Logs are not sent:", err)
		e.reportLogs(dispatcherapi.LogsEvent{Event: dispatcherapi.LogsNotSent, Reason: err.Error()}, logsCallWait)
	}
}

func (e *execution) startVector(environ []string, continues bool) error {
	if e.cfg.vector == "" {
		return errors.New("the machine has no Vector program (" + EnvVector + " is not set)")
	}
	program, err := exec.LookPath(e.cfg.vector)
	if err != nil {
		return fmt.Errorf("no Vector (%s) on the machine: %w", e.cfg.vector, err)
	}
	// With no Docker, Vector would refuse its containers source and stop:
	// the files would not go either. The end's container step does the
	// same check.
	_, err = exec.LookPath(e.cfg.docker)
	docker := err == nil
	if !docker && len(e.task.Logs.Files) == 0 {
		return errors.New("nothing to send: the machine has no Docker (" + EnvDocker +
			"), and the Factory file's logs.files is empty")
	}
	checking, cancel := context.WithTimeout(context.Background(), keyCheckWait)
	err = checkLogsKey(checking, logsURL(e.task), e.task.Logs.Key)
	cancel()
	if err != nil {
		return err
	}
	data := e.cfg.vectorData()
	if err := removeAll(data); err != nil {
		return fmt.Errorf("delete the Vector data directory of an earlier Execution: %w", err)
	}
	if err := os.Mkdir(data, 0o700); err != nil {
		return fmt.Errorf("make the Vector data directory: %w", err)
	}
	if err := e.runUser.give(data); err != nil {
		return fmt.Errorf("give the Vector data directory to the run user: %w", err)
	}
	b, err := json.Marshal(newVectorFile(e.task, e.checkout, data, docker, continues))
	if err != nil {
		return err
	}
	config := e.cfg.vectorConfig()
	// Vector runs as the run user, so the run user can read its
	// configuration, but not change it: else the agent could make Vector
	// start a program.
	if err := writeSecret(config, b, 0o440, e.runUser.share); err != nil {
		return fmt.Errorf("write the Vector configuration: %w", err)
	}
	cgroup, err := killboundary.Open("vector-" + e.cfg.execution)
	if err != nil {
		return fmt.Errorf("make the cgroup of Vector: %w", err)
	}
	v := &vector{cgroup: cgroup, stderr: tail{max: 4096}, done: make(chan struct{})}
	v.cmd = exec.Command(program, "--config", config)
	v.cmd.Dir = data
	v.cmd.Env = e.runUser.env(harnessEnv(environ, ""))
	v.cmd.Stdout = e.log
	v.cmd.Stderr = io.MultiWriter(e.log, &v.stderr, &v.dropped)
	// Vector is not in the Execution's cgroup: it stops when the wrapper
	// stops, also before the end.
	v.cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	e.runUser.start(v.cmd)
	e.mu.Lock()
	if e.logsStopped {
		e.mu.Unlock()
		cgroup.Remove(emptyWait)
		return errors.New("the Execution ended before Vector started")
	}
	err = cgroup.Start(v.cmd)
	if err == nil {
		e.vector = v
	}
	e.mu.Unlock()
	if err != nil {
		cgroup.Remove(emptyWait)
		return fmt.Errorf("start Vector: %w", err)
	}
	e.reportLogs(dispatcherapi.LogsEvent{Event: dispatcherapi.LogsStarted}, logsCallWait)
	go func() {
		v.cmd.Wait()
		if v.claimed.CompareAndSwap(false, true) {
			reason := fmt.Sprintf("Vector exited before the end of the Execution (%s)", v.cmd.ProcessState)
			if out := strings.TrimSpace(lastLines(v.stderr.String(), 5)); out != "" {
				reason += ": " + out
			}
			fmt.Fprintln(e.log, "wrapper:", reason)
			e.reportLogs(dispatcherapi.LogsEvent{Event: dispatcherapi.LogsNotSent, Reason: reason}, logsCallWait)
		}
		close(v.done)
	}()
	return nil
}

// stopLogs is the end's Vector step. It comes after the container step,
// so that Vector sends the last lines of the containers. It gives Vector
// fileReadWait to read the last lines of the files. Then it sends SIGTERM.
// Vector must send what it has and exit in vectorStopWait from the start
// of the step. If not, the wrapper kills its cgroup. In a preemption, also
// one that comes during the step, the step has no fileReadWait and
// shorter waits.
func (e *execution) stopLogs() {
	e.mu.Lock()
	e.logsStopped = true
	v := e.vector
	e.mu.Unlock()
	if v == nil {
		return
	}
	defer func() {
		// Vector runs as the run user, so the agent can make it start a
		// process. Nothing in its cgroup outlives the end.
		if err := v.cgroup.Kill(); err != nil {
			fmt.Fprintln(e.log, "wrapper: cgroup.kill of Vector:", err)
		}
		if err := v.cgroup.Remove(emptyWait); err != nil {
			fmt.Fprintln(e.log, "wrapper: remove the cgroup of Vector:", err)
		}
		if err := removeAll(e.cfg.vectorData()); err != nil {
			fmt.Fprintln(e.log, "wrapper: delete the Vector data directory:", err)
		}
	}()
	if !v.claimed.CompareAndSwap(false, true) {
		// Vector exited before the end, and its logs_not_sent event says so.
		<-v.done
		return
	}
	stop := time.Now()
	stopWait, readWait, callWait := e.vectorWait, fileReadWait, logsCallWait
	preempting := e.marked.Done()
	preempt := func() {
		preempting = nil
		if e.owner.Load() == ownerPreemption {
			stopWait = min(stopWait, time.Since(stop)+preemptVectorWait)
			readWait, callWait = 0, preemptLogsCallWait
		}
	}
	if e.owner.Load() == ownerPreemption {
		preempt()
	}
	// until waits until Vector exits (true), or until the time *wait from
	// the start of the step. A preemption makes the wait shorter.
	until := func(wait *time.Duration) bool {
		for {
			timer := time.NewTimer(time.Until(stop.Add(*wait)))
			select {
			case <-v.done:
				timer.Stop()
				return true
			case <-timer.C:
				return false
			case <-preempting:
				timer.Stop()
				preempt()
			}
		}
	}
	if len(e.task.Logs.Files) > 0 {
		until(&readWait)
	}
	_ = v.cmd.Process.Signal(syscall.SIGTERM)
	var reasons []string
	if !until(&stopWait) {
		if err := v.cgroup.Kill(); err != nil {
			fmt.Fprintln(e.log, "wrapper: cgroup.kill of Vector:", err)
			_ = v.cmd.Process.Kill()
		}
		<-v.done
		reasons = append(reasons, fmt.Sprintf("Vector did not stop in %s, so the wrapper killed it: "+
			"the Logs that it had not sent are lost", stopWait))
	}
	if v.dropped.reason != "" {
		reasons = append(reasons, "the ingest refused some Logs ("+v.dropped.reason+"), and Vector dropped them")
	}
	ev := dispatcherapi.LogsEvent{Event: dispatcherapi.LogsStopped, Reason: strings.Join(reasons, "; "),
		DrainSeconds: time.Since(stop).Seconds()}
	fmt.Fprintf(e.log, "wrapper: Vector stopped in %.1fs\n", ev.DrainSeconds)
	e.reportLogs(ev, callWait)
}

// droppedRequests keeps the reason of the first batch that the ingest
// refused with an answer that Vector does not send again, such as 401 or
// 413. Vector writes each line of its stderr in one write.
type droppedRequests struct{ reason string }

// droppedRequest is the line of Vector 0.63.0, such as: Not retriable;
// dropping the request. reason="Default retry strategy: Unauthorized"
var droppedRequest = regexp.MustCompile(`Not retriable; dropping the request\. reason="(?:Default retry strategy: )?([^"]*)"`)

func (d *droppedRequests) Write(p []byte) (int, error) {
	if d.reason == "" {
		if m := droppedRequest.FindSubmatch(p); m != nil {
			d.reason = string(m[1])
		}
	}
	return len(p), nil
}

// reportLogs sends ev with the logs call. The call and its tries end in
// wait.
func (e *execution) reportLogs(ev dispatcherapi.LogsEvent, wait time.Duration) {
	ev.At = e.cfg.clock().UTC()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if _, err := e.client.callAgain(ctx, "logs", ev, 3); err != nil {
		fmt.Fprintf(e.log, "wrapper: the logs call (%s): %v\n", ev.Event, err)
	}
}

// checkLogsKey sends an empty batch of Logs with the key. EventStore
// answers 401 or 403 to a key that it refuses, and Vector would then drop
// each batch. Another answer, or no answer, leaves the sends to Vector,
// which sends again after a failure.
func checkLogsKey(ctx context.Context, url, key string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, http.NoBody)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/x-ndjson")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("the ingest (%s) refused the key of logs.key: %s: %s", url, resp.Status,
		strings.TrimSpace(string(body)))
}
