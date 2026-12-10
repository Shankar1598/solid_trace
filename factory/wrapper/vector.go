package wrapper

import (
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

// keyCheckWait is the longest time of the check of the key.
const keyCheckWait = 10 * time.Second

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
		f.Sources["files"] = map[string]any{"type": "file", "include": include, "read_from": readFrom}
		// lines replaces the whole event, so the path relative to the
		// checkout goes past it in the event's metadata.
		f.Transforms["file_path"] = map[string]any{"type": "remap", "inputs": []string{"files"},
			"source": fmt.Sprintf("%%file = slice!(string!(.file), %d)\n", len(checkout)+1)}
		lines = append(lines, "file_path")
	}
	f.Transforms["lines"] = map[string]any{"type": "remap", "inputs": lines, "source": linesProgram}
	f.Transforms["run"] = map[string]any{"type": "remap", "inputs": []string{"lines"}, "source": runProgram(task)}
	f.Sinks["solidtrace"] = map[string]any{"type": "http", "inputs": []string{"run"},
		"uri": logsURL(task), "method": "post",
		// The key is in the file as it is: Vector does not read the
		// environment for a value in its configuration (0.63.0).
		"auth":     map[string]any{"strategy": "bearer", "token": task.Logs.Key},
		"encoding": map[string]any{"codec": "json"}, "framing": map[string]any{"method": "newline_delimited"},
		"request":     map[string]any{"headers": map[string]any{"Content-Type": "application/x-ndjson"}},
		"batch":       map[string]any{"timeout_secs": 1},
		"healthcheck": map[string]any{"enabled": false}}
	return f
}

func logsURL(task dispatcherapi.Task) string {
	return strings.TrimRight(task.IngestURL, "/") + "/api/logs"
}

// runProgram is the VRL program that adds the Run's fields to each Log,
// and the file of a line from a file.
func runProgram(task dispatcherapi.Task) string {
	return ".run_id = " + vrlString(task.RunID) + "\n" +
		".execution_id = " + vrlString(task.ExecutionID) + "\n" +
		".repository = " + vrlString(task.Repository) + "\n" +
		".branch = " + vrlString(task.Branch) + "\n" +
		"if %file != null {\n  .file = %file\n  .service = \"file\"\n  del(.container)\n}\n"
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
	cmd    *exec.Cmd
	cgroup killBoundary
	stderr tail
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
	docker := e.cfg.docker != ""
	if !docker && len(e.task.Logs.Files) == 0 {
		return errors.New("nothing to send: the machine has no Docker program (" + EnvDocker +
			" is not set), and the Factory file's logs.files is empty")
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
	if err := writeSecret(config, b, 0o400, e.runUser.own); err != nil {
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
	v.cmd.Stderr = io.MultiWriter(e.log, &v.stderr)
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
// of the step. If not, the wrapper kills its cgroup. In a preemption, the
// step has no fileReadWait and shorter waits.
func (e *execution) stopLogs() {
	e.mu.Lock()
	e.logsStopped = true
	v := e.vector
	e.mu.Unlock()
	if v == nil {
		return
	}
	defer func() {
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
	stopWait, readWait, callWait := e.vectorWait, fileReadWait, logsCallWait
	if e.owner.Load() == ownerPreemption {
		stopWait, readWait, callWait = min(stopWait, preemptVectorWait), 0, preemptLogsCallWait
	}
	stop := time.Now()
	waited := time.After(stopWait)
	if len(e.task.Logs.Files) > 0 {
		select {
		case <-time.After(readWait):
		case <-v.done:
		}
	}
	_ = v.cmd.Process.Signal(syscall.SIGTERM)
	ev := dispatcherapi.LogsEvent{Event: dispatcherapi.LogsStopped}
	select {
	case <-v.done:
	case <-waited:
		if err := v.cgroup.Kill(); err != nil {
			fmt.Fprintln(e.log, "wrapper: cgroup.kill of Vector:", err)
			_ = v.cmd.Process.Kill()
		}
		<-v.done
		ev.Reason = fmt.Sprintf("Vector did not stop in %s, so the wrapper killed it: the Logs that it had not sent are lost",
			stopWait)
	}
	ev.DrainSeconds = time.Since(stop).Seconds()
	fmt.Fprintf(e.log, "wrapper: Vector stopped in %.1fs\n", ev.DrainSeconds)
	e.reportLogs(ev, callWait)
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
