package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	linkSession = "6f1c2a7e-3b4d-4e5f-8a9b-0c1d2e3f4a5b"
	linkSocket  = agentsocket.Env + "=/no/agent.sock"
	linkPR      = `"https://github.com/acme/shop/pull/7"`

	organizationURLPrefix = agentsocket.OrganizationURLEnv + "="
)

// cliWith runs the CLI's main with only the SolidTrace variables of env, and
// with a sign-in to Acme when signedIn.
func cliWith(t *testing.T, signedIn bool, env []string, args ...string) (int, string, string) {
	t.Helper()
	config, claude := t.TempDir(), t.TempDir()
	if signedIn {
		if err := (credentials.Store{Dir: config}).Save(credentials.Credentials{InstanceURL: "https://console.example.com/",
			RefreshToken: "str_acme", Organization: &credentials.Organization{Name: "Acme", Slug: "acme"}}); err != nil {
			t.Fatal(err)
		}
	}
	project := filepath.Join(claude, "projects", "-repo")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, linkSession+".jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, args...)
	cmd.Env = append(append(os.Environ(), "SOLIDTRACE_TEST_MAIN=1", "SOLIDTRACE_CONFIG_DIR="+config, "CLAUDE_CONFIG_DIR="+claude,
		"CLAUDE_CODE_SESSION_ID="+linkSession, "SOLIDTRACE_ORG=", dispatcherapi.EnvTokenFile+"=", agentsocket.Env+"=",
		organizationURLPrefix), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

func wantRecordLink(t *testing.T, signedIn bool, env []string, pr, want string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "record.json")
	record := `{"version":2,"sessions":[],"pr":` + pr + `,"round":1,"story":{"started_from":"s","changes":[],"reviews":[],` +
		`"after_review":[],"sessions":[]},"reviews":[],"findings":[],"confirmations":[]}`
	if err := os.WriteFile(file, []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := cliWith(t, signedIn, env, "review", "final", file)
	first, rest, _ := strings.Cut(stdout, "\n")
	if code != 0 || stderr != "" || !strings.HasPrefix(first, "record: round 1, ") || rest != want {
		t.Errorf("exit %d\nstdout: %s\nstderr: %s\nwant exit 0, the record line and %q", code, stdout, stderr, want)
	}
}

func TestTheRecordLinkInARunIsTheOneOfASignedInComputer(t *testing.T) {
	const link = "link: https://console.example.com/acme/review_records/record?key="
	for _, c := range []struct{ name, pr, want string }{
		{"a PR", linkPR, link + "https%3A%2F%2Fgithub.com%2Facme%2Fshop%2Fpull%2F7\n"},
		{"no PR", "null", link + linkSession + "\n"},
	} {
		t.Run(c.name+" on a signed-in computer", func(t *testing.T) { wantRecordLink(t, true, nil, c.pr, c.want) })
		t.Run(c.name+" in a Run", func(t *testing.T) {
			wantRecordLink(t, false, []string{linkSocket, organizationURLPrefix + "https://console.example.com/acme"}, c.pr, c.want)
		})
		t.Run(c.name+" in a Run with a slash at the end", func(t *testing.T) {
			wantRecordLink(t, false, []string{linkSocket, organizationURLPrefix + "https://console.example.com/acme/"}, c.pr, c.want)
		})
	}
}

func TestTheRecordLinkInARunComesOnlyFromTheOrganizationURL(t *testing.T) {
	t.Run("before the sign-in", func(t *testing.T) {
		wantRecordLink(t, true, []string{linkSocket, organizationURLPrefix + "https://factory.example.com/globex"}, "null",
			"link: https://factory.example.com/globex/review_records/record?key="+linkSession+"\n")
	})
	t.Run("no variable and a sign-in", func(t *testing.T) { wantRecordLink(t, true, []string{linkSocket}, "null", "") })
	t.Run("no variable and no sign-in", func(t *testing.T) { wantRecordLink(t, false, []string{linkSocket}, "null", "") })
}

func TestOutsideARunTheOrganizationURLChangesNothing(t *testing.T) {
	env := []string{organizationURLPrefix + "https://factory.example.com/globex"}
	t.Run("the record link of the sign-in", func(t *testing.T) {
		wantRecordLink(t, true, env, "null", "link: https://console.example.com/acme/review_records/record?key="+linkSession+"\n")
	})
	t.Run("no record link with no sign-in", func(t *testing.T) { wantRecordLink(t, false, env, "null", "") })
	t.Run("the Artifact commands with no sign-in", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "report.md")
		if err := os.WriteFile(file, []byte("# Report\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"add", file}, {"update", linkSession, file}, {"delete", linkSession}} {
			code, stdout, stderr := cliWith(t, false, env, append([]string{"artifact"}, args...)...)
			want := "solidtrace artifact " + args[0] + ": not signed in: run 'solidtrace login <Console URL>'\n"
			if code != 1 || stdout != "" || stderr != want {
				t.Errorf("%q: exit %d\nstdout: %s\nstderr: %s\nwant exit 1 and %s", args, code, stdout, stderr, want)
			}
		}
	})
}
