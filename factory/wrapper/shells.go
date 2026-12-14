package wrapper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/solidtrace/cli/dispatcherapi"
)

// PrepareShellsCommand is the wrapper's command that prepares the home of a
// dev environment for each shell of the person. The wrapper runs it as the
// run user, so it writes only what that user can write, and it follows the
// links in the home, as the person's own programs do.
const PrepareShellsCommand = "prepare-shells"

const shellFileName = ".profile.factory"

// shellInclude is the line that reads the shell file in the person's
// startup files. A second read of the file does no harm.
const shellInclude = `[ -r ~/` + shellFileName + ` ] && . ~/` + shellFileName

// shellFile is the content of ~/.profile.factory. Each shell that reads it
// gets the variables of the dev environment, and an interactive shell that
// starts in the home or in / goes to the Project's folder. A non-interactive
// shell (bash -c, as scp and rsync run it) stays where it starts. A shell
// of the run user gets the person's Claude token and sign-in when the
// secrets have them.
func (e *execution) shellFile() string {
	dir := shellQuote(e.workDir)
	claudeToken, tokenFile := shellQuote(e.cfg.claudeToken()), shellQuote(e.cfg.tokenFile())
	return "# SolidTrace writes this file at each start of the dev environment. The next start replaces it.\n" +
		"if [ -r " + claudeToken + " ]; then\n" +
		"\tCLAUDE_CODE_OAUTH_TOKEN=$(cat " + claudeToken + ") && export CLAUDE_CODE_OAUTH_TOKEN\n" +
		"fi\n" +
		"if [ -r " + tokenFile + " ]; then export " + dispatcherapi.EnvTokenFile + "=" + tokenFile + "; fi\n" +
		"export CLAUDE_CONFIG_DIR=" + shellQuote(e.cfg.claudeConfig) + "\n" +
		"case $- in\n" +
		`*i*) case $PWD in "$HOME"|/) [ -d ` + dir + ` ] && cd ` + dir + " ;; esac ;;\n" +
		"esac\n"
}

// prepareShells runs PrepareShellsCommand as the run user, before the shell
// is ready. A failure gives a note in the shell: the dev environment starts.
func (e *execution) prepareShells(ctx context.Context, environ []string) {
	program, err := ownProgram()
	if err == nil {
		err = e.runAsRunUser(ctx, environ, program, PrepareShellsCommand, e.cfg.home, e.shellFile(),
			e.cfg.claudeTemplate, e.cfg.claudeConfig, e.cfg.tokenFile(), e.checkout, e.workDir)
	}
	if err != nil {
		fmt.Fprintf(e.log, "wrapper: warning: prepare the shells: %v\n", err)
		e.addShellNote("the wrapper could not prepare your shells (" + err.Error() + "). A new shell can start in " +
			"your home, and claude can show its first-start screens.")
	}
}

// PrepareShells writes the shell file in HOME, puts its include line in the
// person's startup files, puts the onboarding and the trust of CHECKOUT and
// each DIR in CONFIG/.claude.json, and there sets the solidtrace MCP server
// of CHECKOUT from the Dev environment token in TOKENFILE.
func PrepareShells(args []string, stderr io.Writer) int {
	if len(args) < 6 {
		fmt.Fprintln(stderr, "wrapper prepare-shells: give HOME FILE TEMPLATE CONFIG TOKENFILE CHECKOUT [DIR...]")
		return 2
	}
	home, file, template, config, tokenFile, checkout, dirs := args[0], args[1], args[2], args[3], args[4], args[5],
		args[6:]
	program, err := ownProgram()
	if err == nil {
		err = errors.Join(replaceFile(filepath.Join(home, shellFileName), []byte(file), 0o644),
			addShellInclude(filepath.Join(home, ".bashrc")), addShellInclude(loginFile(home)),
			prepareClaudeJSON(config, template, true, append([]string{checkout}, dirs...)...))
	}
	if err == nil {
		err = setSolidTraceMCP(config, program, tokenFile, checkout)
	}
	if err != nil {
		fmt.Fprintln(stderr, "wrapper prepare-shells:", err)
		return 1
	}
	return 0
}

// loginFile is the startup file that a login bash reads: the first of
// ~/.bash_profile, ~/.bash_login and ~/.profile that is there. With none,
// it is ~/.profile, which sh reads too.
func loginFile(home string) string {
	for _, name := range []string{".bash_profile", ".bash_login"} {
		if _, err := os.Stat(filepath.Join(home, name)); err == nil {
			return filepath.Join(home, name)
		}
	}
	return filepath.Join(home, ".profile")
}

// addShellInclude puts the include line at the start of path, only when path
// does not have the exact line. At the start, a line of the person that
// stops the read of the file (a return, or an exec of tmux) cannot skip it.
func addShellInclude(path string) error {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if line == shellInclude {
			return nil
		}
	}
	return replaceFile(path, append([]byte(shellInclude+"\n"), b...), 0o644)
}

// replaceFile writes b to path with a temporary file and a rename, so a
// shell never reads a part of the file. When path is a link, it writes at
// the link's target, as includeScript does, so the link stays. It keeps the
// mode of the file that is there; a new file gets perm.
func replaceFile(path string, b []byte, perm os.FileMode) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	part, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".part")
	if err != nil {
		return err
	}
	_, err = part.Write(b)
	if err == nil {
		err = part.Chmod(perm)
	}
	if cerr := part.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(part.Name(), path)
	}
	if err != nil {
		os.Remove(part.Name())
	}
	return err
}
