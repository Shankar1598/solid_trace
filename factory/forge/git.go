package forge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// credentialConfig first clears each other helper for baseURL, so a
// helper of the machine cannot answer in its place.
func credentialConfig(baseURL, user, tokenFile string) ([]GitSetting, error) {
	if !filepath.IsAbs(tokenFile) || strings.ContainsAny(tokenFile, "'\n\r") {
		return nil, fmt.Errorf("the token file must be an absolute path with no ' and no line break, not %q", tokenFile)
	}
	key := "credential." + baseURL + ".helper"
	helper := `!f() { test "$1" = get || exit 0; echo username=` + user +
		`; printf 'password=%s\n' "$(cat '` + tokenFile + `')"; }; f`
	return []GitSetting{{Key: key, Value: ""}, {Key: key, Value: helper}}, nil
}

func scrub(token, s string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "[token]")
}

type gitRemote struct {
	forge   string
	f       Forge
	token   string
	wipRefs string
	hint    func(status int) string
}

func (g gitRemote) saveWIP(ctx context.Context, dir, repository, runID, commit string) (string, error) {
	ref, err := wipRef(g.wipRefs, runID)
	if err != nil {
		return "", err
	}
	if commit == "" || strings.HasPrefix(commit, "-") {
		return "", fmt.Errorf("a save needs a commit id, not %q", commit)
	}
	out, err := g.push(ctx, dir, repository, "--force", commit+":"+ref)
	if err != nil {
		hint := g.gitHint(out)
		if hint == "" && g.wipRefs != WIPInBranches && strings.Contains(out, "[remote rejected]") {
			hint = "If the forge permits only branches, the operator sets the work-in-progress refs to " + WIPInBranches
		}
		return "", g.error("save the work-in-progress ref "+ref, repository, out, err, hint)
	}
	return ref, nil
}

func (g gitRemote) gitHint(out string) string {
	switch {
	case strings.Contains(out, "Authentication failed") || strings.Contains(out, "returned error: 401"):
		return g.hint(http.StatusUnauthorized)
	case strings.Contains(out, "returned error: 403"):
		return g.hint(http.StatusForbidden)
	}
	return ""
}

func (g gitRemote) push(ctx context.Context, dir, repository string, args ...string) (string, error) {
	target, err := g.f.CloneURL(repository)
	if err != nil {
		return "", err
	}
	secrets, err := os.MkdirTemp("", "forge-token-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(secrets)
	tokenFile := filepath.Join(secrets, "token")
	if err := os.WriteFile(tokenFile, []byte(g.token), 0o600); err != nil {
		return "", err
	}
	settings, err := g.f.CredentialConfig(tokenFile)
	if err != nil {
		return "", err
	}
	return runGit(ctx, dir, GitArgs(settings), append([]string{"push", "--no-verify", "--porcelain", target}, args...)...)
}

func (g gitRemote) error(action, repository, out string, err error, hint string) error {
	message := scrub(g.token, lastLines(out, 3))
	if message == "" {
		message = err.Error()
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		message = "git did not run: " + err.Error()
	}
	return &Error{Forge: g.forge, Action: action, Repository: repository, Message: message, Hint: hint}
}

func lastLines(out string, n int) string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" && line != "Done" && !strings.HasPrefix(line, "To ") {
			lines = append(lines, line)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "; ")
}

func runGit(ctx context.Context, dir string, extra []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append(extra, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}
