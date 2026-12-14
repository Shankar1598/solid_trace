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

const PrepareShellsCommand = "prepare-shells"

const shellFileName = ".profile.factory"

const shellInclude = `[ -r ~/` + shellFileName + ` ] && . ~/` + shellFileName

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

func PrepareShells(args []string, stderr io.Writer) int {
	if len(args) < 6 {
		fmt.Fprintln(stderr, "wrapper prepare-shells: give HOME FILE TEMPLATE CONFIG TOKENFILE CHECKOUT [DIR...]")
		return 2
	}
	home, file, template, config, tokenFile, checkout, dirs := args[0], args[1], args[2], args[3], args[4], args[5],
		args[6:]
	err := errors.Join(replaceFile(filepath.Join(home, shellFileName), []byte(file), 0o644),
		addShellInclude(filepath.Join(home, ".bashrc")), addShellInclude(loginFile(home)),
		prepareClaudeJSON(config, template, true, append([]string{checkout}, dirs...)...))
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
