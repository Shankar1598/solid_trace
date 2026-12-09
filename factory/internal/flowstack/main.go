// Command flowstack is the factory part of the Seam 5 flow stack: the
// real Dispatcher and the real wrapper against the real SolidTrace (the
// dev Console and EventStore), with the Seam 3 fakes for the Runner, the
// Harness, the Forge and the Tracker only. A Playwright flow
// (console/e2e/flows/runs.spec.ts) builds it, starts it, and stops it.
//
// Its environment:
//
//	FLOWSTACK_CONSOLE_URL        Console (the OAuth issuer, child tokens, MCP)
//	FLOWSTACK_INGEST_URL         EventStore's ingest (run events, uploads)
//	DISPATCHER_SOLIDTRACE_TOKEN  the Dispatcher's API token at Console
//
// When it is ready, it prints one JSON line on stdout: the Dispatcher's
// URL, the URL of its control API, and the fake Forge's token. It stops
// when its stdin closes or at SIGTERM, and then stops each wrapper.
//
// The control API is for the flow only, and is not the Dispatcher's:
//
//	POST /repos {"name": "workspace/name"}  a repository on the fake Forge
//	POST /push {"repo": "workspace/name", "files": {...}, "message": "..."}
//	                                        a person's push of the files to main on the fake Forge
//	POST /agent {"lines": [...]}            the harness script of the next Execution
//	GET  /executions                        the Executions that the Runner started
//	GET  /executions/<id>/output            what the Execution's wrapper wrote (its log)
//	GET  /terminals                         the take-over terminals that hc run started, oldest first
//	POST /terminals/<n>/type {"line": "...", "want": "...", "shell": false}
//	                                        types a line into the nth terminal (from 1), as the person,
//	                                        when its harness started (at once with shell, a dev
//	                                        environment's shell), and waits until its screen holds want
//	POST /person-tokens {"token": "...", "person": "..."}
//	                                        a person's API token on the fake Forge
//	GET  /pushes                            the git pushes on the fake Forge, with who pushed (the token's person)
//	GET  /commits?repo=workspace/name&ref=  the commit of the ref, and the authors of it and its parent
//	GET  /child-tokens                      each child token that Console made, with its scopes,
//	                                        Agent sessions and Project limit
//
// "flowstack demo up" and "flowstack demo down" are the factory demo
// (bin/factory-demo, demo.go): the same Dispatcher for a person's dev
// stack, with Runs of different outcomes.
//
// The program is also the wrapper, the harness and the agent's solidtrace
// CLI, by its program name (factorytest.MainIfAsked).
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/internal/factorytest"
)

func main() {
	factorytest.MainIfAsked()
	if len(os.Args) > 1 && os.Args[1] == "demo" {
		os.Exit(runDemo(os.Args[2:]))
	}
	os.Exit(run())
}

func run() int {
	console, ingest := os.Getenv("FLOWSTACK_CONSOLE_URL"), os.Getenv("FLOWSTACK_INGEST_URL")
	token := os.Getenv("DISPATCHER_SOLIDTRACE_TOKEN")
	if console == "" || ingest == "" || token == "" {
		fmt.Fprintln(os.Stderr, "flowstack: set FLOWSTACK_CONSOLE_URL, FLOWSTACK_INGEST_URL and DISPATCHER_SOLIDTRACE_TOKEN")
		return 2
	}
	t := newProcessTB()
	defer t.cleanup()

	children := &childTokens{next: http.DefaultTransport}
	env := factorytest.New(t, factorytest.RealClock, factorytest.AtSolidTrace(console, ingest, token),
		factorytest.WithHTTP(&http.Client{Timeout: 30 * time.Second, Transport: children}), factorytest.Executions,
		withEnvironmentKind)

	control := httptest.NewServer(controlAPI(env, children))
	t.Cleanup(control.Close)

	ready, _ := json.Marshal(map[string]string{
		"dispatcher_url": env.URL(), "control_url": control.URL, "forge_token": env.Forge.Token,
	})
	fmt.Println(string(ready))

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	stdinClosed := make(chan struct{})
	go func() {
		io.Copy(io.Discard, os.Stdin)
		close(stdinClosed)
	}()
	select {
	case <-stop:
	case <-stdinClosed:
	}
	fmt.Fprintf(os.Stderr, "flowstack: stopping; the Dispatcher's log:\n%s", env.Logs())
	return 0
}

// withEnvironmentKind gives the Dispatcher the environment machine kind
// dev-local, for the dev environments of a flow. Its VM commands do
// nothing: each Execution is a local wrapper process.
func withEnvironmentKind(e *factorytest.Env) {
	e.Config.MachineKinds = append(slices.Clone(factorytest.MachineKinds),
		dispatcher.MachineKind{Name: "dev-local", MemoryMB: 1024, Purpose: dispatcher.PurposeEnvironment, Max: 2})
	e.Config.EnvironmentCreate, e.Config.EnvironmentDelete, e.Config.EnvironmentDiskDelete = "true", "true", "true"
}

func controlAPI(env *factorytest.Env, children *childTokens) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /repos", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name string }
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Name == "" {
			http.Error(w, `give {"name": "workspace/name"}`, http.StatusBadRequest)
			return
		}
		env.Forge.AddRepo(body.Name, nil)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /push", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Repo, Message string
			Files         map[string]string
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Repo == "" || len(body.Files) == 0 || body.Message == "" {
			http.Error(w, `give {"repo": "workspace/name", "files": {...}, "message": "..."}`, http.StatusBadRequest)
			return
		}
		env.Forge.Push(body.Repo, "main", body.Files, body.Message)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /agent", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Lines []string }
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Lines) == 0 {
			http.Error(w, `give {"lines": [...]}`, http.StatusBadRequest)
			return
		}
		env.Runner.Agent(body.Lines...)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /executions", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"executions": env.Runner.Dispatched()})
	})
	mux.HandleFunc("GET /executions/{id}/output", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, env.Runner.Fake.Output(r.PathValue("id")))
	})
	mux.HandleFunc("GET /terminals", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"terminals": env.Runner.TakeOver.Terminals()})
	})
	mux.HandleFunc("POST /terminals/{n}/type", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Line, Want string
			Shell      bool
		}
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 1 || json.NewDecoder(r.Body).Decode(&body) != nil || body.Line == "" {
			http.Error(w, `give a terminal number from 1, and {"line": "...", "want": "...", "shell": false}`, http.StatusBadRequest)
			return
		}
		hc := env.Runner.TakeOver
		terminal, err := hc.WaitForTerminal(n, time.Minute)
		// A dev environment's terminal is a shell, with no harness to start.
		if err == nil && !body.Shell {
			_, err = hc.WaitForScreen(terminal, `"subtype":"init"`, time.Minute)
		}
		if err == nil {
			err = hc.Type(terminal, body.Line)
		}
		screen := ""
		if err == nil {
			screen, err = hc.WaitForScreen(terminal, body.Want, time.Minute)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusGatewayTimeout)
			return
		}
		writeJSON(w, map[string]any{"screen": screen})
	})
	mux.HandleFunc("POST /person-tokens", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Token, Person string }
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Token == "" || body.Person == "" {
			http.Error(w, `give {"token": "...", "person": "..."}`, http.StatusBadRequest)
			return
		}
		env.Forge.AddPersonToken(body.Token, body.Person)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /pushes", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"pushes": env.Forge.Pushes()})
	})
	mux.HandleFunc("GET /commits", func(w http.ResponseWriter, r *http.Request) {
		repo, ref := r.URL.Query().Get("repo"), r.URL.Query().Get("ref")
		commit, ok := env.Forge.Ref(repo, ref)
		if !ok {
			http.Error(w, "no ref "+ref+" in "+repo, http.StatusNotFound)
			return
		}
		authors := strings.Split(strings.TrimSpace(env.Forge.Git(repo, "log", "-2", "--format=%an <%ae>", commit)), "\n")
		writeJSON(w, map[string]any{"commit": commit, "authors": authors})
	})
	mux.HandleFunc("GET /child-tokens", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"child_tokens": children.list()})
	})
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// childToken is one child token that Console made for the Dispatcher.
type childToken struct {
	ID              any      `json:"id"`
	Secret          string   `json:"secret"`
	Scopes          []string `json:"scopes"`
	AgentSessionIDs []string `json:"agent_session_ids"`
	// ProjectID is the Project limit of an mcp:read token (an Issue or a
	// Monitor Run's), and "" for a token with none.
	ProjectID string `json:"project_id"`
	ExpiresAt string `json:"expires_at"`
}

// childTokens is the Dispatcher's transport to SolidTrace. It keeps each
// child token that Console makes (POST /api/child_tokens), so that the
// flow can use an Execution's token as the wrapper does. The wrapper
// keeps it in memory only; this is the flow's one way to see it.
type childTokens struct {
	next http.RoundTripper

	mu     sync.Mutex
	tokens []childToken
}

func (c *childTokens) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.URL.Path != "/api/child_tokens" {
		return c.next.RoundTrip(req)
	}
	var sent []byte
	if req.Body != nil {
		var err error
		if sent, err = io.ReadAll(req.Body); err != nil {
			return nil, err
		}
		req.Body.Close()
		req.Body = io.NopCloser(bytes.NewReader(sent))
	}
	resp, err := c.next.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusCreated {
		return resp, err
	}
	answer, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(answer))
	if err != nil {
		return resp, nil
	}
	var request struct {
		Scopes          []string `json:"scopes"`
		AgentSessionIDs []string `json:"agent_session_ids"`
		ProjectID       any      `json:"project_id"`
		ExpiresAt       string   `json:"expires_at"`
	}
	var made struct {
		APIToken struct {
			ID any `json:"id"`
		} `json:"api_token"`
		Secret string `json:"secret"`
	}
	json.Unmarshal(sent, &request)
	json.Unmarshal(answer, &made)
	c.mu.Lock()
	c.tokens = append(c.tokens, childToken{ID: made.APIToken.ID, Secret: made.Secret, Scopes: request.Scopes,
		AgentSessionIDs: request.AgentSessionIDs, ProjectID: projectID(request.ProjectID), ExpiresAt: request.ExpiresAt})
	c.mu.Unlock()
	return resp, nil
}

// projectID is a Project limit as text: Console's ids are numbers, and the
// request may send one as a number or as a string. Nothing gives "".
func projectID(v any) string {
	switch id := v.(type) {
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(id, 'f', -1, 64)
	default:
		return fmt.Sprint(id)
	}
}

func (c *childTokens) list() []childToken {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]childToken{}, c.tokens...)
}

// processTB is the testing.TB that factorytest needs, for a process that
// is not a test: a failure prints its message and stops the process, and
// the cleanups run at the end, last first. Only the methods that
// factorytest and its fakes call are here; another method panics.
type processTB struct {
	// TB is nil: it gives the type testing.TB's private method.
	testing.TB
	mu       sync.Mutex
	cleanups []func()
}

func newProcessTB() *processTB { return &processTB{} }

func (p *processTB) Helper() {}

func (p *processTB) Cleanup(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cleanups = append(p.cleanups, f)
}

func (p *processTB) TempDir() string {
	dir, err := os.MkdirTemp("", "flowstack-")
	if err != nil {
		p.Fatal(err)
	}
	p.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func (p *processTB) Logf(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }

func (p *processTB) Errorf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "flowstack: "+format+"\n", args...)
}

func (p *processTB) Fatal(args ...any) { p.Fatalf("%s", fmt.Sprint(args...)) }

func (p *processTB) Fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "flowstack: "+format+"\n", args...)
	p.cleanup()
	os.Exit(1)
}

func (p *processTB) Skipf(format string, args ...any) { p.Fatalf(format, args...) }

// cleanup runs the cleanups one time, last first.
func (p *processTB) cleanup() {
	p.mu.Lock()
	cleanups := p.cleanups
	p.cleanups = nil
	p.mu.Unlock()
	for i := len(cleanups) - 1; i >= 0; i-- {
		cleanups[i]()
	}
}
