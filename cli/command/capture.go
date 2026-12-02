package command

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/capture"
)

// LogFile is capture's local log in the config directory.
const LogFile = "capture.log"

// logLimit is the size at which the log moves to capture.log.1.
const logLimit = 1 << 20

// hookInputLimit is how much of the hook input capture reads. The input of
// PostToolUse has the tool's result, with whole files and base64 images, so
// it can have many MiB. Input over the limit is not JSON, and starts nothing.
const hookInputLimit = 64 << 20

// captureHook uploads the new bytes of the Agent session that the hook
// input on stdin names, then does auto-update. It is a hook of Claude
// Code, so it never fails to the hook: a failure goes to the local log
// only, and the exit code is 0.
func captureHook(ctx context.Context, env Env) int {
	log := &localLog{path: filepath.Join(env.ConfigDir, LogFile), now: env}
	server, err := runCapture(ctx, env, log)
	if err != nil {
		log.Printf("%v", err)
	}
	updateAfterCapture(ctx, env, log, server)
	return 0
}

// detachHook is the plugin's hook: it reads the hook input, starts
// `solidtrace capture` in the background with it when that is due, and
// returns at once. So a hook never makes Claude Code wait for the network.
// It sends no request itself, and it exits 0 also when the start fails (the
// local log says why).
func detachHook(env Env) int {
	log := &localLog{path: filepath.Join(env.ConfigDir, LogFile), now: env}
	in, err := readHookInput(env)
	if err == nil && env.Detach == nil {
		err = fmt.Errorf("capture: this machine cannot start a background capture")
	}
	if err == nil {
		start, claimErr := capture.ClaimStart(env.ConfigDir, in, env.Now)
		if claimErr != nil {
			log.Printf("capture %s: keep the time of the start: %v", in.SessionID, claimErr)
		}
		if !start {
			return 0
		}
		// Only the four fields: the hook input of Stop also holds the last
		// reply, and that of PostToolUse the tool's result. The background
		// capture does not need them.
		data, _ := json.Marshal(in)
		if err = env.Detach(data); err != nil {
			err = fmt.Errorf("capture %s: start in the background: %w", in.SessionID, err)
		}
	}
	if err != nil {
		log.Printf("%v", err)
	}
	return 0
}

func readHookInput(env Env) (capture.Input, error) {
	var in capture.Input
	if env.Stdin == nil {
		return in, fmt.Errorf("capture: no hook input")
	}
	data, err := io.ReadAll(io.LimitReader(env.Stdin, hookInputLimit))
	if err != nil {
		return in, fmt.Errorf("capture: read the hook input: %w", err)
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return in, fmt.Errorf("capture: the hook input is not JSON: %w", err)
	}
	return in, nil
}

// runCapture uploads, and gives the server's version that the answers
// had ("": no answer had one), also when the upload failed.
func runCapture(ctx context.Context, env Env, log *localLog) (string, error) {
	in, err := readHookInput(env)
	if err != nil {
		return "", err
	}
	c, err := env.capturer(log)
	if err != nil {
		return "", fmt.Errorf("capture %s: %w", in.SessionID, err)
	}
	switch {
	case in.HookEventName != capture.SessionStart:
		if err = c.Capture(ctx, in); err != nil {
			err = fmt.Errorf("capture %s: %w", in.SessionID, err)
		}
	case !filepath.IsAbs(in.TranscriptPath):
		err = fmt.Errorf("sweep: the transcript path %q is not absolute", in.TranscriptPath)
	default:
		// <projects>/<project>/<id>.jsonl
		err = c.Sweep(ctx, filepath.Dir(filepath.Dir(in.TranscriptPath)))
	}
	return c.API.ServerVersion(), err
}

// capturer is the Capturer of the stored sign-in.
func (env Env) capturer(log *localLog) (*capture.Capturer, error) {
	source := env.Source()
	creds, err := source.Credentials()
	if err != nil {
		return nil, err
	}
	return &capture.Capturer{
		API: &agentapi.Client{IngestURL: creds.IngestURL, HTTP: env.HTTP, Tokens: source, Version: env.Version,
			Warnings: log},
		Dir:    env.ConfigDir,
		Signin: signinName(creds.InstanceURL, creds.IngestURL, creds.Organization.Slug),
		Now:    env.Now,
		Log:    log.Printf,
	}, nil
}

func signinName(instance, ingest, organization string) string {
	return instance + " " + ingest + " " + organization
}

// localLog appends lines to capture's log. It is also the version
// warning's writer.
type localLog struct {
	mu   sync.Mutex
	path string
	now  Env
}

func (l *localLog) Printf(format string, args ...any) {
	_, _ = l.Write([]byte(fmt.Sprintf(format, args...)))
}

func (l *localLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := l.now.Now().UTC().Format("2006-01-02T15:04:05Z") + " " + strings.TrimRight(string(p), "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return 0, err
	}
	if info, err := os.Stat(l.path); err == nil && info.Size() > logLimit {
		_ = os.Rename(l.path, l.path+".1")
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if _, err := f.WriteString(line); err != nil {
		return 0, err
	}
	return len(p), nil
}
