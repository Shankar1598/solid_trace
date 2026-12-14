package wrapper

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	pushWait      = 2 * time.Minute
	pushRetryWait = 2 * time.Second
)

var factoryCommitter = dispatcherapi.Committer{Name: "SolidTrace Factory", Email: "factory@solidtrace.invalid"}

func (e *execution) committer() dispatcherapi.Committer {
	if e.task.Committer != nil {
		return *e.task.Committer
	}
	return factoryCommitter
}

func (e *execution) setup(ctx context.Context, environ []string) error {
	if err := e.checkoutRun(ctx, environ); err != nil {
		return err
	}
	e.startLogs(environ, false)
	if e.task.Setup != "" {
		return e.runSetupCommand(ctx, environ)
	}
	return nil
}

func (e *execution) checkoutRun(ctx context.Context, environ []string) error {
	e.restoring.Store(e.task.Restore != nil || e.interactive())
	repository, err := checkRepository(e.task.Repository)
	if err != nil {
		return err
	}
	folder, err := checkFolder(e.task.Folder)
	if err != nil {
		return err
	}
	if e.task.Branch == "" {
		return errors.New("the task names no Run's branch")
	}
	secrets := e.cfg.secrets()
	if strings.ContainsAny(secrets, "'\n") {
		return fmt.Errorf("the secrets directory %q has a quote or a new line", secrets)
	}
	if err := e.deleteSecrets(); err != nil {
		return fmt.Errorf("delete what an earlier Execution left: %w", err)
	}
	// A wrapper that did not get to its clean-up (it was killed, or the
	// machine lost its power) left its checkout and home at the fixed
	// paths: git cannot clone into a folder that is not empty.
	if !e.environment() {
		for _, dir := range []string{e.cfg.workspace, e.cfg.home} {
			if err := removeAll(dir); err != nil {
				return fmt.Errorf("delete what an earlier Execution left: %w", err)
			}
		}
	}
	if err := e.makeSecrets(); err != nil {
		return err
	}
	if err := e.makeRunUserDirs(); err != nil {
		return err
	}
	checkout := e.cfg.checkout(repository)
	if e.environment() {
		if err := e.moveAsideCheckout(ctx, environ, checkout); err != nil {
			return err
		}
	}
	if err := e.writeGitConfig(ctx, environ, secrets); err != nil {
		return err
	}
	if err := e.writeMCP(); err != nil {
		return err
	}
	if err := e.runUser.mkdirAll(filepath.Dir(checkout)); err != nil {
		return err
	}
	if err := e.prepareHome(ctx); err != nil {
		return err
	}
	branch := e.task.Branch
	pushed := false
	if !e.environment() {
		_, code, err := e.git(ctx, environ, "", "ls-remote", "--exit-code", "--heads", "--", e.task.CloneURL,
			"refs/heads/"+branch)
		pushed = err == nil
		if err != nil && code != 2 {
			return fmt.Errorf("clone %s: find the Run's branch %s: %w", e.task.Repository, branch, err)
		}
	}
	clone := []string{"clone", "--quiet", "--recurse-submodules"}
	switch {
	case pushed:
		clone = append(clone, "--branch", branch)
	case e.task.BaseBranch != "":
		clone = append(clone, "--branch", e.task.BaseBranch)
	}
	clone = append(clone, "--", e.task.CloneURL, checkout)
	if _, _, err := e.git(ctx, environ, "", clone...); err != nil {
		return fmt.Errorf("clone %s: %w", e.task.Repository, err)
	}
	e.checkout = checkout
	if !pushed {
		for _, args := range [][]string{
			{"checkout", "--quiet", "--no-track", "-b", branch},
			{"config", "branch." + branch + ".remote", "origin"},
			{"config", "branch." + branch + ".merge", "refs/heads/" + branch},
		} {
			if _, _, err := e.git(ctx, environ, checkout, args...); err != nil {
				return fmt.Errorf("make the Run's branch %s: %w", branch, err)
			}
		}
	}
	tip, _, err := e.git(ctx, environ, checkout, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("find the start of the Run's branch %s: %w", branch, err)
	}
	e.startTip = strings.TrimSpace(tip)
	e.remoteTip.Store(e.startTip)
	if err := e.restoreWork(ctx, environ, pushed); err != nil {
		return err
	}
	if e.environment() {
		e.noteRunBranch(ctx, environ)
	}
	e.workDir = filepath.Join(checkout, folder)
	if info, err := os.Stat(e.workDir); err != nil || !info.IsDir() {
		return fmt.Errorf("the repository %s has no folder %s, the Project's folder", e.task.Repository, folder)
	}
	if e.task.Resume {
		resumed, session, err := e.uploads.restore(ctx, e.runUser)
		if err != nil {
			return fmt.Errorf("restore the Agent session %s: %w", e.task.SessionID, err)
		}
		e.resumed = resumed
		e.task.SessionID = session
	}
	return nil
}

func (e *execution) moveAsideCheckout(ctx context.Context, environ []string, checkout string) error {
	if _, err := os.Lstat(checkout); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	aside := checkout + ".unmarked-" + e.cfg.clock().UTC().Format("20060102T150405Z")
	if err := e.runAsRunUser(ctx, environ, "mv", "-T", "--", checkout, aside); err != nil {
		return fmt.Errorf("move the checkout that has no mark of a Run to %s: %w", aside, err)
	}
	fmt.Fprintf(e.log, "wrapper: the checkout %s has no mark of a Run: the wrapper moved it to %s and clones again\n",
		checkout, aside)
	e.movedAside = aside
	e.addShellNote(movedAsideNote(aside))
	return nil
}

func movedAsideNote(aside string) string {
	return "the checkout on this disk had no mark of a Run (for example, you cloned it again by hand), so it is now " +
		"in " + aside + ", and this checkout is a new clone."
}

func (e *execution) runAsRunUser(ctx context.Context, environ []string, name string, args ...string) error {
	return e.runAsRunUserTo(ctx, environ, nil, nil, name, args...)
}

// runAsRunUserTo runs the program as the run user, with extra after the
// environment of git. With a stdout, the program's output goes there, and
// only its stderr goes into the error.
func (e *execution) runAsRunUserTo(ctx context.Context, environ, extra []string, stdout io.Writer, name string,
	args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = e.cfg.home
	cmd.Env = append(e.gitEnv(environ, ""), extra...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = gitWait
	e.runUser.start(cmd)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if stdout != nil {
		cmd.Stdout = stdout
	}
	err := e.boundary.Start(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	if err != nil {
		return fmt.Errorf("%s: %v: %s", name, err, lastLines(out.String(), 5))
	}
	return nil
}

func (e *execution) makeRunUserDirs() error {
	for _, dir := range []string{e.cfg.workspace, e.cfg.home, e.cfg.cache} {
		if err := e.runUser.mkdirAll(dir); err != nil {
			return err
		}
		if err := e.runUser.give(dir); err != nil {
			return err
		}
	}
	return nil
}

func (e *execution) writeGitConfig(ctx context.Context, environ []string, secrets string) error {
	var b strings.Builder
	gitURL := strings.TrimRight(e.task.GitURL, "/")
	if e.task.GitURL != "" {
		base, err := url.Parse(e.task.GitURL)
		if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" ||
			strings.ContainsAny(e.task.GitURL, "\"\\\n") {
			return fmt.Errorf("the forge's git URL %q is not an HTTPS URL", e.task.GitURL)
		}
	}
	if e.task.ForgeToken != "" {
		if gitURL == "" {
			return errors.New("the task gives a forge token but no git URL of the forge")
		}
		helper := filepath.Join(secrets, "git-credential")
		token := filepath.Join(secrets, "forge-token")
		if err := writeSecret(token, []byte(e.task.ForgeToken), 0o440, e.runUser.share); err != nil {
			return err
		}
		if strings.ContainsAny(e.task.ForgeUsername, "\n\x00") {
			return errors.New("the forge user name has a new line")
		}
		script := "#!/bin/sh\n# The git credential helper of the Execution: the task's forge token.\n" +
			"test \"$1\" = get || exit 0\n" +
			"printf 'username=%s\\n' " + shellQuote(e.task.ForgeUsername) + "\n" +
			"printf 'password=%s\\n' \"$(cat '" + token + "')\"\n"
		if err := writeSecret(helper, []byte(script), 0o440, e.runUser.share); err != nil {
			return err
		}
	}
	if gitURL != "" {
		host, _, _ := strings.Cut(e.task.Repository, "/")
		b.WriteString("[url \"" + gitURL + "/\"]\n")
		for _, base := range sshBases(host) {
			b.WriteString("\tinsteadOf = " + gitValue(base) + "\n")
		}
	}
	committer := e.committer()
	if strings.ContainsAny(committer.Name+committer.Email, "\n\r\x00") {
		return errors.New("the task's committer has a new line")
	}
	b.WriteString("[user]\n\tname = " + gitValue(committer.Name) + "\n\temail = " + gitValue(committer.Email) + "\n")
	path := e.cfg.factoryGitConfig()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("replace the git settings of the factory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(b.String())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := e.runUser.give(path); err != nil {
		return err
	}
	if err := e.runAsRunUser(ctx, environ, "sh", "-c", includeScript, "sh", e.cfg.gitConfig(), path,
		gitValue(path)); err != nil {
		fmt.Fprintf(e.log, "wrapper: warning: include %s in %s: %v\n", path, e.cfg.gitConfig(), err)
		e.addShellNote("git does not use the factory's settings (the forge's token, and the name in commits): " +
			"add [include] path = " + gitValue(path) + " at the start of ~/.gitconfig.")
	}
	return nil
}

const includeScript = `f=$1 path=$2 quoted=$3
if [ -f "$f" ] && git config --file "$f" --no-includes --get-all include.path | grep -qxF -- "$path"; then
	exit 0
fi
real=$(readlink -f -- "$f") || exit 1
tmp=$(mktemp -- "$real.XXXXXX") || exit 1
{ printf '[include]\n\tpath = %s\n' "$quoted"; if [ -f "$real" ]; then cat -- "$real"; fi; } >"$tmp" &&
	mv -f -- "$tmp" "$real" || { rm -f -- "$tmp"; exit 1; }
`

// sshBases are the bases of the forge's git URLs over ssh, in the scp form
// and the ssh form. They are for the host and for its SSH-only host:
// Bitbucket, the one Forge, has ssh.bitbucket.org with the same repositories.
func sshBases(host string) []string {
	return []string{"git@" + host + ":", "ssh://git@" + host + "/",
		"git@ssh." + host + ":", "ssh://git@ssh." + host + "/"}
}

func gitValue(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func (e *execution) push(environ []string, saved string) string {
	e.prMu.Lock()
	defer e.prMu.Unlock()
	if e.checkout == "" {
		return ""
	}
	tip, err := readBranch(filepath.Join(e.checkout, ".git"), e.task.Branch)
	if err != nil {
		return e.pushFailed(fmt.Sprintf("the push before the end: %v", err))
	}
	if tip == e.startTip || tip == e.remoteTip.Load() {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), pushWait)
	defer cancel()
	run, done, err := e.pushRepository(ctx, environ)
	if err != nil {
		return e.pushFailed(fmt.Sprintf("the push before the end: %v", err))
	}
	defer done()
	if remote, ok := e.remoteTip.Load().(string); ok && run("merge-base", "--is-ancestor", tip, remote) == nil {
		return ""
	}
	branch := "refs/heads/" + e.task.Branch
	err = run("push", "--quiet", "--no-verify", "--", e.task.CloneURL, tip+":"+branch)
	if err != nil {
		select {
		case <-time.After(pushRetryWait):
		case <-ctx.Done():
		}
		err = run("push", "--quiet", "--no-verify", "--", e.task.CloneURL, tip+":"+branch)
	}
	if err == nil {
		e.remoteTip.Store(tip)
		return ""
	}
	if e.restoring.Load() {
		return e.pushFailed(fmt.Sprintf("the push of the Run's branch before the end failed (%v); %v", err, errRestoring))
	}
	wip, werr := e.wipRef()
	if werr == nil && saved != "" {
		if saved == tip || run("merge-base", "--is-ancestor", tip, saved) == nil {
			return e.pushFailed(fmt.Sprintf("the push of the Run's branch before the end failed (%v); its commits are in the work-in-progress save in %s", err, wip))
		}
		return e.pushFailed(fmt.Sprintf("the push of the Run's branch before the end failed (%v), and the work-in-progress save in %s does not have its commits: the agent's HEAD was not on the branch", err, wip))
	}
	if werr != nil {
		return e.pushFailed(fmt.Sprintf("the push of the Run's branch before the end failed (%v), and its commits cannot go to a work-in-progress ref: %v", err, werr))
	}
	if werr := run("push", "--quiet", "--no-verify", "--force", "--", e.task.CloneURL, tip+":"+wip); werr != nil {
		return e.pushFailed(fmt.Sprintf("the push of the Run's branch before the end failed (%v), and the save of its commits to %s failed too (%v)", err, wip, werr))
	}
	return e.pushFailed(fmt.Sprintf("the push of the Run's branch before the end failed (%v); its commits are in %s", err, wip))
}

func (e *execution) pushForPR(ctx context.Context, environ []string) error {
	tip, err := readBranch(filepath.Join(e.checkout, ".git"), e.task.Branch)
	if err != nil {
		return fmt.Errorf("read the Run's branch %s: %w", e.task.Branch, err)
	}
	ctx, cancel := context.WithTimeout(ctx, pushWait)
	defer cancel()
	run, done, err := e.pushRepository(ctx, environ)
	if err != nil {
		return err
	}
	defer done()
	if err := run("push", "--quiet", "--no-verify", "--", e.task.CloneURL, tip+":refs/heads/"+e.task.Branch); err != nil {
		return fmt.Errorf("the push of the Run's branch %s failed (%s): %w", e.task.Branch, pushAdvice(err), err)
	}
	e.remoteTip.Store(tip)
	return nil
}

func pushAdvice(err error) string {
	if out := err.Error(); strings.Contains(out, "refusing to allow") && strings.Contains(out, "workflow") {
		return "the forge refuses a change to .github/workflows from the connection's token: " +
			"an Admin gives the token the Workflows permission, or a person pushes that change"
	}
	return "pull, merge and try again"
}

func (e *execution) pushRepository(ctx context.Context, environ []string, objects ...string) (run func(args ...string) error, done func(), err error) {
	dir, err := os.MkdirTemp(e.cfg.dir, "push-")
	if err != nil {
		return nil, nil, err
	}
	done = func() { os.RemoveAll(dir) }
	env := e.pushEnv(environ, dir)
	run = func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir, cmd.Env = dir, env
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = gitWait
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %v: %s", args[0], err, lastLines(string(out), 5))
		}
		return nil
	}
	if err := run("init", "--quiet", "--bare", dir); err != nil {
		done()
		return nil, nil, err
	}
	if len(objects) == 0 {
		objects = []string{filepath.Join(e.checkout, ".git", "objects")}
	}
	alternates := strings.Join(objects, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "objects", "info", "alternates"), []byte(alternates), 0o600); err != nil {
		done()
		return nil, nil, err
	}
	return run, done, nil
}

func (e *execution) pushFailed(text string) string {
	fmt.Fprintln(e.log, "wrapper:", text)
	return text
}

func (e *execution) pushEnv(environ []string, dir string) []string {
	var env []string
	for _, kv := range harnessEnv(environ, "") {
		if !strings.HasPrefix(kv, "GIT_") && !strings.HasPrefix(kv, "HOME=") {
			env = append(env, kv)
		}
	}
	env = append(env, "HOME="+dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
	if e.task.ForgeToken != "" {
		auth := base64.StdEncoding.EncodeToString([]byte(e.task.ForgeUsername + ":" + e.task.ForgeToken))
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: Basic "+auth)
	}
	return env
}

func readBranch(gitDir, branch string) (string, error) {
	if info, err := os.Lstat(gitDir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("the checkout has no .git folder")
	}
	id, err := readRef(gitDir, "refs/heads/"+branch)
	if errors.Is(err, errNoRef) {
		return "", fmt.Errorf("the checkout has no Run's branch %s", branch)
	}
	if err != nil {
		return "", fmt.Errorf("the Run's branch %s: %w", branch, err)
	}
	return id, nil
}

var errNoRef = errors.New("no such ref")

func readRef(gitDir, ref string) (string, error) {
	if info, err := os.Lstat(filepath.Join(gitDir, ref)); err == nil && info.Mode().IsRegular() {
		b, err := os.ReadFile(filepath.Join(gitDir, ref))
		if err != nil {
			return "", err
		}
		if id := strings.TrimSpace(string(b)); objectID(id) {
			return id, nil
		}
		return "", fmt.Errorf("%s is not a commit id", ref)
	}
	if b, err := os.ReadFile(filepath.Join(gitDir, "packed-refs")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if id, name, ok := strings.Cut(line, " "); ok && name == ref && objectID(id) {
				return id, nil
			}
		}
	}
	return "", errNoRef
}

func readHead(gitDir string) (string, error) {
	path := filepath.Join(gitDir, "HEAD")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s has no HEAD file", gitDir)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	head := strings.TrimSpace(string(b))
	if objectID(head) {
		return head, nil
	}
	ref, ok := strings.CutPrefix(head, "ref: ")
	if !ok || !strings.HasPrefix(ref, "refs/heads/") || !plainParts(strings.Split(ref, "/")) {
		return "", fmt.Errorf("the HEAD of %s is not a branch or a commit", gitDir)
	}
	id, err := readRef(gitDir, ref)
	if errors.Is(err, errNoRef) {
		return "", fmt.Errorf("the branch %s of %s has no commit", strings.TrimPrefix(ref, "refs/heads/"), gitDir)
	}
	return id, err
}

func objectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func (e *execution) cleanUp() {
	e.removeSecrets()
	if e.environment() {
		return
	}
	for _, dir := range []string{e.cfg.workspace, e.cfg.home} {
		if err := removeAll(dir); err != nil {
			fmt.Fprintln(e.log, "wrapper: delete after the Execution:", err)
		}
	}
}

func (e *execution) removeSecrets() {
	if err := e.deleteSecrets(); err != nil {
		fmt.Fprintln(e.log, "wrapper: delete after the Execution:", err)
	}
}

const secretsMountOptions = "mode=0700,size=16m,nosuid,nodev,noexec"

func (e *execution) makeSecrets() error {
	secrets := e.cfg.secrets()
	if err := os.Mkdir(secrets, 0o700); err != nil {
		return err
	}
	args := []string{"-t", "tmpfs", "-o", secretsMountOptions, "tmpfs", secrets}
	if out, err := exec.Command(e.cfg.mount, args...).CombinedOutput(); err != nil {
		fmt.Fprintf(e.log, "wrapper: the secrets stay on the disk, because the tmpfs mount at %s failed: %v: %s\n",
			secrets, err, strings.Join(strings.Fields(lastLines(string(out), 3)), " "))
	}
	if err := e.runUser.share(secrets, 0o750); err != nil {
		return err
	}
	if e.task.ClaudeToken != "" {
		if err := writeSecret(e.cfg.claudeToken(), []byte(e.task.ClaudeToken), 0o440, e.runUser.share); err != nil {
			return err
		}
	}
	if e.task.DevEnvironmentToken == nil {
		return nil
	}
	b, err := json.Marshal(e.task.DevEnvironmentToken)
	if err != nil {
		return err
	}
	return writeSecret(e.cfg.tokenFile(), b, 0o440, e.runUser.share)
}

// deleteSecrets deletes the secret files of the Execution, then the tmpfs
// mount and the directory. A process that has a file of the directory
// open does not stop the unmount: the memory goes when it closes the file.
func (e *execution) deleteSecrets() error {
	secrets := e.cfg.secrets()
	if err := removeAll(secrets); err != nil {
		return err
	}
	if !mountPoint(secrets) {
		return nil
	}
	if err := syscall.Unmount(secrets, syscall.MNT_DETACH); err != nil {
		return fmt.Errorf("unmount the secrets at %s: %w", secrets, err)
	}
	return os.Remove(secrets)
}

func mountPoint(path string) bool {
	mounted, err := mountPoints("/proc/self/mountinfo")
	return err == nil && mounted[path]
}

func mountPoints(mountinfo string) (map[string]bool, error) {
	b, err := os.ReadFile(mountinfo)
	if err != nil {
		return nil, err
	}
	mounted := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		if fields := strings.Fields(line); len(fields) > 4 {
			mounted[mountinfoPath.Replace(fields[4])] = true
		}
	}
	return mounted, nil
}

var mountinfoPath = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

func removeAll(dir string) error {
	if emptied(dir, os.RemoveAll(dir)) {
		return nil
	}
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(path, 0o700)
		}
		return nil
	})
	err := os.RemoveAll(dir)
	if emptied(dir, err) {
		return nil
	}
	return err
}

func emptied(dir string, err error) bool {
	if err == nil {
		return true
	}
	if !errors.Is(err, syscall.EBUSY) {
		return false
	}
	entries, readErr := os.ReadDir(dir)
	return readErr == nil && len(entries) == 0
}

func (e *execution) gitEnv(environ []string, socket string) []string {
	return append(append(e.runUser.env(harnessEnv(environ, socket)),
		"HOME="+e.cfg.home,
		"GIT_CONFIG_GLOBAL="+e.cfg.gitConfig(),
		"XDG_CONFIG_HOME="+filepath.Join(e.cfg.home, ".config"),
		"XDG_CACHE_HOME="+e.cfg.cache), e.credentialEnv()...)
}

// credentialEnv gives the forge token's helper to git, only for the
// forge's git URL: another host that asks for credentials gets none. git
// reads this configuration after each file, so the empty helper first
// clears each helper of the files, such as the person's helper = store
// in a kept ~/.gitconfig, which would write the token to the disk. sh
// reads the helper, because the secrets tmpfs is noexec.
func (e *execution) credentialEnv() []string {
	if e.task.ForgeToken == "" || e.task.GitURL == "" {
		return nil
	}
	key := "credential." + strings.TrimRight(e.task.GitURL, "/") + "/.helper"
	return []string{"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=" + key, "GIT_CONFIG_VALUE_0=",
		"GIT_CONFIG_KEY_1=" + key, "GIT_CONFIG_VALUE_1=!sh '" + filepath.Join(e.cfg.secrets(), "git-credential") + "'"}
}

const gitWait = 2 * time.Second

func (e *execution) git(ctx context.Context, environ []string, dir string, args ...string) (string, int, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	if dir == "" {
		// Not the wrapper's working directory: on an agent machine it is
		// Nomad's task directory, which the run user cannot reach, and
		// git stops when it cannot stat it. The save's git runs there too.
		cmd.Dir = "/"
	}
	// When ctx ends (a stop or a limit), the command's process group is
	// killed: git and its remote helper, which holds the output open.
	// After gitWait the wait stops all the same.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = gitWait
	cmd.Env = append(e.gitEnv(environ, ""), "GIT_CONFIG_GLOBAL="+e.cfg.factoryGitConfig(), "GIT_TERMINAL_PROMPT=0")
	e.runUser.start(cmd)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := e.boundary.Start(cmd)
	if err == nil {
		if err = cmd.Wait(); errors.Is(err, exec.ErrWaitDelay) {
			err = nil
		}
	}
	if err != nil {
		return out.String(), cmd.ProcessState.ExitCode(), fmt.Errorf("git %s: %v: %s", args[0], err, lastLines(out.String(), 20))
	}
	return out.String(), 0, nil
}

func projectDirName(repository string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, repository)
}

func checkRepository(repository string) (string, error) {
	parts := strings.Split(repository, "/")
	if len(parts) < 3 || !plainParts(parts) {
		return "", fmt.Errorf("the repository %q is not host/workspace/name", repository)
	}
	return repository, nil
}

func checkFolder(folder string) (string, error) {
	if folder == "" {
		return "", nil
	}
	if !plainParts(strings.Split(folder, "/")) {
		return "", fmt.Errorf("the Project's folder %q is not a path in the repository", folder)
	}
	return folder, nil
}

func plainParts(parts []string) bool {
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.ContainsAny(p, "\\\x00\n") {
			return false
		}
	}
	return true
}
