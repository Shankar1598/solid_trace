package wrapper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const PrepareShellsCommand = "prepare-shells"

const shellFileName = ".profile.factory"

const shellInclude = `[ -r ~/` + shellFileName + ` ] && . ~/` + shellFileName

func (e *execution) shellFile() string {
	dir := shellQuote(e.workDir)
	tokenFile, bin := shellQuote(e.cfg.tokenFile()), shellQuote(e.cfg.localBin())
	return "# SolidTrace writes this file at each start of the dev environment. The next start replaces it.\n" +
		"case $PATH in " + bin + ":*) ;; *) PATH=" + bin + ":$PATH && export PATH ;; esac\n" +
		"if [ -r " + tokenFile + " ]; then export " + dispatcherapi.EnvTokenFile + "=" + tokenFile + "; fi\n" +
		"export CLAUDE_CONFIG_DIR=" + shellQuote(e.cfg.claudeConfig) + "\n" +
		"case $- in\n" +
		`*i*) case $PWD in "$HOME"|/) [ -d ` + dir + ` ] && cd ` + dir + " ;; esac ;;\n" +
		"esac\n"
}

func (e *execution) prepareShells(ctx context.Context, environ []string) {
	program, err := ownProgram()
	if err == nil {
		err = e.runAsRunUser(ctx, environ, program, PrepareShellsCommand, e.cfg.home, e.shellFile(),
			e.cfg.claudeConfig, e.cfg.tokenFile(), e.checkout)
	}
	if err != nil {
		fmt.Fprintf(e.log, "wrapper: warning: prepare the shells: %v\n", err)
		e.addShellNote("the wrapper could not prepare your shells (" + err.Error() + "). A new shell can start in " +
			"your home, and claude can start in manual mode.")
	}
}

const claudeInstallWait = 3 * time.Minute

// installClaude makes Claude Code's own native install in the home of a
// dev environment, as on the person's computer: ~/.local/bin/claude, and
// its versions in ~/.local/share/claude. The home is on the data disk, so
// the install, its updates and the person's /login stay for the next dev
// environment on the disk. A home that has the install keeps it.
func (e *execution) installClaude(ctx context.Context, environ []string) {
	if _, err := os.Stat(filepath.Join(e.cfg.localBin(), "claude")); err == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, claudeInstallWait)
	defer cancel()
	if err := e.runAsRunUserTo(ctx, environ, []string{"CLAUDE_CONFIG_DIR=" + e.cfg.claudeConfig}, nil,
		e.cfg.harness, "install"); err != nil {
		fmt.Fprintf(e.log, "wrapper: warning: install claude in the home: %v\n", err)
		e.addShellNote("the wrapper could not install claude in your home (" + err.Error() + "). So claude is the " +
			"version of the image, which does not update itself. To try again, run: claude install")
	}
}

func PrepareShells(args []string, stderr io.Writer) int {
	if len(args) != 5 {
		fmt.Fprintln(stderr, "wrapper prepare-shells: give HOME FILE CONFIG TOKENFILE CHECKOUT")
		return 2
	}
	home, file, config, tokenFile, checkout := args[0], args[1], args[2], args[3], args[4]
	err := errors.Join(replaceFile(filepath.Join(home, shellFileName), []byte(file), 0o644),
		addShellInclude(filepath.Join(home, ".bashrc")), addShellInclude(loginFile(home)),
		addClaudeDefaults(config))
	program, mcpErr := ownProgram()
	if mcpErr == nil {
		mcpErr = setSolidTraceMCP(config, program, tokenFile, checkout)
	}
	if err = errors.Join(err, mcpErr); err != nil {
		fmt.Fprintln(stderr, "wrapper prepare-shells:", err)
		return 1
	}
	return 0
}

// addClaudeDefaults puts the two defaults of a dev environment in the
// person's Claude Code settings, only when the settings have no value for
// them: auto mode, and the full-screen display. It keeps each value that
// the person set, and each other key.
func addClaudeDefaults(config string) error {
	path := filepath.Join(config, "settings.json")
	settings, err := loadJSONObject(path)
	if err != nil {
		return err
	}
	changed := false
	if _, has := settings["tui"]; !has {
		settings["tui"], changed = "fullscreen", true
	}
	permissions, isObject := settings["permissions"].(map[string]any)
	if _, has := settings["permissions"]; !has {
		permissions, isObject = map[string]any{}, true
	}
	if _, has := permissions["defaultMode"]; isObject && !has {
		permissions["defaultMode"], settings["permissions"], changed = "auto", permissions, true
	}
	if !changed {
		return nil
	}
	b, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(config, 0o700); err != nil {
		return err
	}
	return replaceFile(path, append(b, '\n'), 0o600)
}

func loginFile(home string) string {
	for _, name := range []string{".bash_profile", ".bash_login"} {
		if _, err := os.Stat(filepath.Join(home, name)); err == nil {
			return filepath.Join(home, name)
		}
	}
	return filepath.Join(home, ".profile")
}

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
