package wrapper

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// RepoPluginsCommand is the wrapper's command that finds the Claude Code
// plugins that the .claude/settings.json of a task Run's folder enables,
// fills the VM's plugin cache with the ones that it does not have, and
// prints the folder of each plugin. The wrapper runs it as the run user.
const RepoPluginsCommand = "repo-plugins"

// repoPluginsWait is the limit of a fill, with the wait for the fill of
// another Execution. Ticket 05 measured 9.3 s for four plugins.
const repoPluginsWait = 2 * time.Minute

// builtinSource is the source of a marketplace that Claude Code has with
// no add: the Anthropic Directory, which needs the account's sign-in.
const builtinSource = "builtin"

// implicitMarketplaces are the marketplaces that a repository can name
// with no extraKnownMarketplaces entry. Claude Code reserves the name
// claude-plugins-official, but a new configuration does not have it.
var implicitMarketplaces = map[string]marketplaceSource{
	"claude-plugins-official":    {Source: "github", Repo: "anthropics/claude-plugins-official"},
	"anthropic-plugin-directory": {Source: builtinSource},
}

// marketplaceSource is the source of an extraKnownMarketplaces entry.
type marketplaceSource struct {
	Source string `json:"source"`
	Repo   string `json:"repo,omitempty"`
	URL    string `json:"url,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Path   string `json:"path,omitempty"`
}

// addArg is the source argument of claude plugin marketplace add ("" for
// a builtin marketplace). A relative path is a path in dir.
func (s marketplaceSource) addArg(dir string) (string, error) {
	var arg string
	switch s.Source {
	case builtinSource:
		return "", nil
	case "github":
		arg = s.Repo
	case "git", "url":
		arg = s.URL
	case "directory", "file":
		arg = s.Path
		if arg != "" && !filepath.IsAbs(arg) {
			arg = filepath.Join(dir, arg)
		}
	default:
		return "", fmt.Errorf("the wrapper adds no marketplace of the source %q, only github, git, url, directory "+
			"and file", s.Source)
	}
	if arg == "" || strings.HasPrefix(arg, "-") {
		return "", fmt.Errorf("the %s source of the marketplace has no usable repo, url or path", s.Source)
	}
	if s.Ref != "" && (s.Source == "github" || s.Source == "git") {
		arg += "#" + s.Ref
	}
	return arg, nil
}

type pluginDir struct {
	ID  string `json:"id"`
	Dir string `json:"dir"`
}

// repoPlugins is what RepoPluginsCommand prints.
type repoPlugins struct {
	Plugins []pluginDir                   `json:"plugins"`
	Failed  []dispatcherapi.PluginFailure `json:"failed"`
}

func (r *repoPlugins) fail(id string, err error) {
	r.Failed = append(r.Failed, dispatcherapi.PluginFailure{Plugin: id, Reason: err.Error()})
}

func (r *repoPlugins) failed(id string) bool {
	return slices.ContainsFunc(r.Failed, func(f dispatcherapi.PluginFailure) bool { return f.Plugin == id })
}

// pluginRecord is the file plugins.json of a cache entry: the folder of
// each plugin that the entry's configuration has.
type pluginRecord struct {
	Plugins map[string]string `json:"plugins"`
}

func readPluginRecord(entry string) pluginRecord {
	var r pluginRecord
	if b, err := os.ReadFile(filepath.Join(entry, "plugins.json")); err == nil {
		_ = json.Unmarshal(b, &r)
	}
	if r.Plugins == nil {
		r.Plugins = map[string]string{}
	}
	return r
}

// RepoPlugins prints, as JSON, the folders of the plugins that DIR's
// .claude/settings.json enables, from the plugin cache in CACHE, which it
// fills with the program CLAUDE. The solidtrace plugin comes from the
// image's MARKETPLACE folder. A plugin that it cannot give is in failed,
// with the reason: the command exits 0.
func RepoPlugins(args []string, stdout, stderr io.Writer) int {
	if len(args) != 4 {
		fmt.Fprintln(stderr, "wrapper repo-plugins: give CLAUDE DIR CACHE MARKETPLACE")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), repoPluginsWait)
	defer cancel()
	if err := json.NewEncoder(stdout).Encode(findRepoPlugins(ctx, args[0], args[1], args[2], args[3])); err != nil {
		fmt.Fprintln(stderr, "wrapper repo-plugins:", err)
		return 1
	}
	return 0
}

func findRepoPlugins(ctx context.Context, claude, dir, cache, image string) repoPlugins {
	var r repoPlugins
	var settings struct {
		EnabledPlugins         map[string]any `json:"enabledPlugins"`
		ExtraKnownMarketplaces map[string]struct {
			Source marketplaceSource `json:"source"`
		} `json:"extraKnownMarketplaces"`
	}
	b, err := os.ReadFile(filepath.Join(dir, ".claude", "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return r
	}
	if err == nil {
		err = json.Unmarshal(b, &settings)
	}
	if err != nil {
		r.fail("", fmt.Errorf("read .claude/settings.json: %w", err))
		return r
	}
	var ids []string
	for id, on := range settings.EnabledPlugins {
		if on == true {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)

	sources := map[string]marketplaceSource{}
	adds := map[string]string{}
	var pending []string
	for _, id := range ids {
		name, marketplace, ok := strings.Cut(id, "@")
		if !ok || name == "" || marketplace == "" || strings.HasPrefix(id, "-") {
			r.fail(id, errors.New("it is not a plugin id of the form name@marketplace"))
			continue
		}
		if id == pluginID {
			folder := filepath.Join(image, filepath.Dir(filepath.Dir(PluginManifest)))
			if _, err := os.Stat(folder); err != nil {
				r.fail(id, fmt.Errorf("the image has no solidtrace plugin: %w", err))
			} else {
				r.Plugins = append(r.Plugins, pluginDir{ID: id, Dir: folder})
			}
			continue
		}
		source, ok := settings.ExtraKnownMarketplaces[marketplace]
		s := source.Source
		if !ok {
			s, ok = implicitMarketplaces[marketplace]
		}
		if !ok {
			r.fail(id, fmt.Errorf("the marketplace %s is not in extraKnownMarketplaces", marketplace))
			continue
		}
		arg, err := s.addArg(dir)
		if err != nil {
			r.fail(id, err)
			continue
		}
		if s.Source == "directory" || s.Source == "file" {
			s.Path = arg
		}
		sources[marketplace], adds[marketplace] = s, arg
		pending = append(pending, id)
	}
	if len(pending) == 0 {
		return r
	}
	// The key changes with a marketplace's source, not with its commits.
	key, _ := json.Marshal(sources)
	sum := sha256.Sum256(key)
	entry := filepath.Join(cache, "claude-plugins", hex.EncodeToString(sum[:8]))
	record := readPluginRecord(entry)
	if slices.ContainsFunc(pending, func(id string) bool { return !exists(record.Plugins[id]) }) {
		record = fillPluginCache(ctx, claude, dir, entry, pending, adds, &r)
	}
	for _, id := range pending {
		if r.failed(id) {
			continue
		}
		switch folder := record.Plugins[id]; {
		case folder == "":
			r.fail(id, errors.New("claude plugin install recorded no folder for it"))
		case !exists(folder):
			r.fail(id, fmt.Errorf("its folder %s is not there", folder))
		default:
			r.Plugins = append(r.Plugins, pluginDir{ID: id, Dir: folder})
		}
	}
	slices.SortFunc(r.Plugins, func(a, b pluginDir) int { return strings.Compare(a.ID, b.ID) })
	return r
}

// fillPluginCache installs each plugin of ids that the entry does not
// have into the entry's configuration, with the lock of the entry, so
// that one Execution fills it and the others wait. It records the folder
// of each plugin that the configuration has, and gives that record.
func fillPluginCache(ctx context.Context, claude, dir, entry string, ids []string, adds map[string]string,
	r *repoPlugins) pluginRecord {
	unlock, err := lockEntry(ctx, entry)
	if err != nil {
		record := readPluginRecord(entry)
		for _, id := range ids {
			if !exists(record.Plugins[id]) {
				r.fail(id, err)
			}
		}
		return record
	}
	defer unlock()
	record := readPluginRecord(entry)
	config := filepath.Join(entry, "config")
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, claude, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+config)
		cmd.WaitDelay = time.Second
		var stdout, out bytes.Buffer
		cmd.Stdout, cmd.Stderr = io.MultiWriter(&stdout, &out), &out
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("claude %s: %v: %s", strings.Join(args, " "), cmp.Or(ctx.Err(), err),
				lastLines(out.String(), 3))
		}
		return stdout.Bytes(), nil
	}
	added := map[string]error{}
	for _, id := range ids {
		if exists(record.Plugins[id]) {
			continue
		}
		_, marketplace, _ := strings.Cut(id, "@")
		err, done := added[marketplace]
		if !done && adds[marketplace] != "" {
			_, err = run("plugin", "marketplace", "add", adds[marketplace])
			added[marketplace] = err
		}
		if err == nil {
			_, err = run("plugin", "install", id)
		}
		if err != nil {
			r.fail(id, err)
		}
	}
	out, err := run("plugin", "list", "--json")
	var listed []struct {
		ID             string `json:"id"`
		InstallPath    string `json:"installPath"`
		ReadFromFolder string `json:"readFromFolder"`
	}
	if err == nil {
		err = json.Unmarshal(out, &listed)
	}
	if err != nil {
		for _, id := range ids {
			if !exists(record.Plugins[id]) && !r.failed(id) {
				r.fail(id, err)
			}
		}
		return record
	}
	for _, p := range listed {
		// A plugin of a directory marketplace loads from that folder, so
		// a marketplace in the repository gives the Run's own files.
		record.Plugins[p.ID] = cmp.Or(p.ReadFromFolder, p.InstallPath)
	}
	b, _ := json.Marshal(record)
	if err := writeFileAtomic(filepath.Join(entry, "plugins.json"), b); err != nil {
		fmt.Fprintln(os.Stderr, "wrapper repo-plugins: record the plugin cache:", err)
	}
	return record
}

// lockEntry makes the entry and takes its lock. The kernel frees the lock
// of a fill that was killed.
func lockEntry(ctx context.Context, entry string) (func(), error) {
	if err := os.MkdirAll(entry, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(entry, "lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, fmt.Errorf("lock the plugin cache: %w", err)
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, fmt.Errorf("another Execution fills the plugin cache, and it did not end in %s", repoPluginsWait)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func writeFileAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func exists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// loadRepoPlugins runs RepoPluginsCommand as the run user, with the
// account's token (a Directory plugin needs the sign-in), and keeps the
// folders for the harness's --plugin-dir. A plugin that fails never fails
// the Run: the plugins event says which and why.
func (e *execution) loadRepoPlugins(ctx context.Context, environ []string) {
	ctx, cancel := context.WithTimeout(ctx, repoPluginsWait+15*time.Second)
	defer cancel()
	var out bytes.Buffer
	program, err := ownProgram()
	if err == nil {
		err = e.runAsRunUserTo(ctx, environ, []string{EnvAccountToken + "=" + e.task.AccountToken}, &out, program,
			RepoPluginsCommand, e.cfg.harness, e.workDir, e.cfg.cache, e.cfg.pluginMarketplace)
	}
	var found repoPlugins
	if err == nil {
		err = json.Unmarshal(out.Bytes(), &found)
	}
	if err != nil {
		found = repoPlugins{}
		found.fail("", fmt.Errorf("find the repository's plugins: %w", err))
	}
	ev := dispatcherapi.PluginsEvent{Loaded: []string{}, Failed: found.Failed}
	for _, p := range found.Plugins {
		e.pluginDirs = append(e.pluginDirs, p.Dir)
		ev.Loaded = append(ev.Loaded, p.ID)
	}
	if len(ev.Loaded)+len(ev.Failed) == 0 {
		return
	}
	fmt.Fprintf(e.log, "wrapper: the harness loads the repository's plugins %v\n", ev.Loaded)
	for _, f := range ev.Failed {
		fmt.Fprintf(e.log, "wrapper: warning: the plugin %s does not load: %s\n", f.Plugin, f.Reason)
	}
	ev.At = e.cfg.clock().UTC()
	call, cancelCall := context.WithTimeout(context.Background(), logsCallWait)
	defer cancelCall()
	if _, err := e.client.callAgain(call, "plugins", ev, 3); err != nil {
		fmt.Fprintf(e.log, "wrapper: the plugins call: %v\n", err)
	}
}

// pluginArgs gives the harness one --plugin-dir for each plugin of the
// repository.
func (e *execution) pluginArgs() []string {
	var args []string
	for _, dir := range e.pluginDirs {
		args = append(args, "--plugin-dir", dir)
	}
	return args
}
