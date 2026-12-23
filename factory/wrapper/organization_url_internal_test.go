package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/agentapi"
	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/dispatcherapi"
)

const organizationURLEnv = "SOLIDTRACE_ORGANIZATION_URL"

// setOrganizationURL gives the task the field as the Dispatcher's answer has
// it ("": an older Dispatcher, with no field).
func setOrganizationURL(t *testing.T, task *dispatcherapi.Task, url string) {
	t.Helper()
	if url == "" {
		return
	}
	answer, err := json.Marshal(map[string]string{"organization_url": url})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(answer, task); err != nil {
		t.Fatal(err)
	}
}

func organizationURLs(environ []string) []string {
	var values []string
	for _, kv := range environ {
		if value, ok := strings.CutPrefix(kv, organizationURLEnv+"="); ok {
			values = append(values, value)
		}
	}
	return values
}

// runToItsEnd runs an Execution whose harness, or whose terminal of a
// take-over, ends at once. It gives the environment of the harness.
func runToItsEnd(t *testing.T, form, organizationURL string, environ []string) []string {
	t.Helper()
	root := t.TempDir()
	remote, _ := seedRemote(t, root)
	seen, harness, hc := filepath.Join(root, "seen"), filepath.Join(root, "harness"), filepath.Join(root, "hc")
	for path, script := range map[string]string{
		harness: "env >" + seen + "\n",
		hc: `case "$1 $2" in
"server status") echo '{"pid":1}' ;;
"run --bg") echo '{"address":"t1"}' ;;
"get --json") echo '{"state":"finished","exit_code":0}' ;;
esac
`,
	} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r := newArtifactRun(t, func(cfg *config, task *dispatcherapi.Task) {
		cfg.workspace, cfg.cache, cfg.harness, cfg.hc = filepath.Join(root, "workspace"), filepath.Join(root, "cache"), harness, hc
		cfg.clock, cfg.limitEvery, cfg.uploadEvery = time.Now, 20*time.Millisecond, time.Hour
		task.CloneURL, task.Branch, task.AccountToken = remote, dispatcherapi.RunBranch("r-1"), "account-token"
		task.Form = form
		setOrganizationURL(t, task, organizationURL)
	})
	r.e.boundary = notItselfBoundary{}
	r.e.memory = emptyMemory(t, r.e.cfg, io.Discard)
	t.Cleanup(r.e.uploads.close)

	end := r.e.work(context.Background(), environ)

	separator := "\n"
	if form == dispatcherapi.FormInteractive {
		// The terminal's program reads the harness's environment from this file.
		seen, separator = filepath.Join(r.e.cfg.secrets(), "harness-env"), "\x00"
	}
	got, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("the harness did not start: %v\nthe end: %+v\n%s", err, end, r.log)
	}
	return strings.Split(strings.TrimSpace(string(got)), separator)
}

func TestTheHarnessGetsTheOrganizationURLOfTheTaskAndNotOfTheMachine(t *testing.T) {
	const url = "https://console.example.com/acme"
	environ := append(os.Environ(), organizationURLEnv+"=https://machine.example.com/old")
	for _, form := range []struct{ name, form string }{
		{"headless", ""},
		{"take-over", dispatcherapi.FormInteractive},
	} {
		for _, c := range []struct {
			name, url string
			want      []string
		}{
			{"with the field", url, []string{url}},
			{"with an older Dispatcher", "", nil},
		} {
			t.Run(form.name+" "+c.name, func(t *testing.T) {
				if got := organizationURLs(runToItsEnd(t, form.form, c.url, environ)); !slices.Equal(got, c.want) {
					t.Errorf("the harness has the values %q of %s, want %q", got, organizationURLEnv, c.want)
				}
			})
		}
	}
}

func TestTheHarnessEnvironmentHasNoOrganizationURLOfTheMachine(t *testing.T) {
	environ := []string{"PATH=/usr/bin", organizationURLEnv + "=https://machine.example.com/old"}
	for _, socket := range []string{"/new.sock", ""} {
		if got := organizationURLs(harnessEnv(environ, socket)); len(got) != 0 {
			t.Errorf("with the socket %q, the environment has %s=%s", socket, organizationURLEnv, got)
		}
	}
}

func TestTheSocketJoinsAnArtifactLinkWithNoHostToTheOrganizationURL(t *testing.T) {
	const link = "/acme/artifacts/" + artifactID
	for _, c := range []struct{ name, organizationURL, link, want string }{
		{"no host", "https://console.example.com/acme", link, "https://console.example.com" + link},
		{"no host, and a Console URL with a path", "https://example.com/solidtrace/acme", link, "https://example.com/solidtrace" + link},
		{"a host", "https://console.example.com/acme", "https://solidtrace.example" + link, "https://solidtrace.example" + link},
		{"no host, and an older Dispatcher", "", link, link},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := serveArtifacts(t, func(_ *config, task *dispatcherapi.Task) { setOrganizationURL(t, task, c.organizationURL) })
			stored := storedArtifact(7)
			stored.URL = c.link
			r.answer = func(w http.ResponseWriter, _ *http.Request, _ solidTraceCall) { answerWith(w, http.StatusOK, stored) }
			want := stored
			want.URL = c.want
			for _, call := range artifactCalls {
				wantArtifact(t, "the "+call.name, r.call(call.method, call.path, call.body), want)
			}
		})
	}
}

func TestTheCLIAddsChangesAndDeletesAnArtifactOnTheWrappersSocketWithNoSignIn(t *testing.T) {
	r := serveArtifacts(t, func(_ *config, task *dispatcherapi.Task) {
		setOrganizationURL(t, task, "https://console.example.com/acme")
	})
	r.answer = func(w http.ResponseWriter, _ *http.Request, call solidTraceCall) {
		if call.method == http.MethodDelete {
			answerWith(w, http.StatusForbidden, dispatcherapi.Problem{Error: "Only the person who uploaded it can delete it."})
			return
		}
		answerWith(w, http.StatusOK, agentapi.Artifact{ID: artifactID, URL: "/acme/artifacts/" + artifactID,
			ContentType: "text/markdown", ByteSize: int64(len(call.body))})
	}
	text := "# Cart\n\nThe key is " + runSecret + ".\n"
	file := filepath.Join(t.TempDir(), "cart.md")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	const link = "https://console.example.com/acme/artifacts/" + artifactID
	line := fmt.Sprintf("%s text/markdown %d B\n", link, len(text))
	for _, c := range []struct {
		args           []string
		code           int
		stdout, stderr string
	}{
		{[]string{"add", file, "--caption", "The cart"}, 0, line, ""},
		{[]string{"update", link, file}, 0, line, ""},
		{[]string{"delete", link}, 1, "", "solidtrace artifact delete: " + link + ": Only the person who uploaded it can delete it.\n"},
	} {
		var stdout, stderr bytes.Buffer
		code := command.Run(context.Background(), append([]string{"artifact"}, c.args...), command.Env{Stdout: &stdout, Stderr: &stderr,
			ConfigDir: t.TempDir(), HTTP: http.DefaultClient, Now: time.Now, Version: "v0.0.1", AgentSocket: r.e.cfg.socket(),
			ClaudeSessionID: runSession})
		if code != c.code || stdout.String() != c.stdout || stderr.String() != c.stderr {
			t.Fatalf("artifact %q: exit %d\nstdout: %s\nstderr: %s\nwant exit %d\nstdout: %s\nstderr: %s", c.args, code,
				stdout.String(), stderr.String(), c.code, c.stdout, c.stderr)
		}
	}
	calls := r.got()
	masked := strings.ReplaceAll(text, runSecret, maskedSecret)
	if len(calls) != 3 || calls[0].path != addPath || calls[0].query.Get("caption") != "The cart" ||
		string(calls[0].body) != masked || string(calls[1].body) != masked {
		t.Fatalf("SolidTrace got %+v, want the add with its caption, the change and the delete, with the Run secret masked", calls)
	}
	for _, call := range calls {
		if got := call.header.Get("Authorization"); got != "Bearer "+firstToken {
			t.Errorf("SolidTrace got %s with the Authorization %q, want the Execution's token", call.method, got)
		}
	}
}
