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
	"maps"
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
// another Execution. A fill of four plugins took 9.3 s.
const repoPluginsWait = 2 * time.Minute

// groupWait is the longest wait for the end of the processes of a killed
// claude. It is in the margin of loadRepoPlugins's limit.
const groupWait = 5 * time.Second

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

// repoPluginsOutput is what RepoPluginsCommand prints: the plugins that
// the harness loads, and the ones that it does not load, with the reason.
type repoPluginsOutput struct {
	Plugins []pluginDir                   `json:"plugins"`
	Failed  []dispatcherapi.PluginFailure `json:"failed"`
}

func (o *repoPluginsOutput) fail(id string, err error) {
	o.Failed = append(o.Failed, dispatcherapi.PluginFailure{Plugin: id, Reason: err.Error()})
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
	if err := json.NewEncoder(stdout).Encode(pluginsOfCheckout(ctx, args[0], args[1], args[2], args[3])); err != nil {
		fmt.Fprintln(stderr, "wrapper repo-plugins:", err)
		return 1
	}
	return 0
}

func pluginsOfCheckout(ctx context.Context, claude, dir, cache, image string) repoPluginsOutput {
	var out repoPluginsOutput
	ids, declared, err := readRepoSettings(dir)
	if err != nil {
		out.fail(dispatcherapi.AllPlugins, err)
		return out
	}
	plan := planPlugins(ids, declared, dir, image, &out)
	if len(plan.ids) > 0 {
		collectCached(ctx, claude, dir, cache, plan, &out)
	}
	slices.SortFunc(out.Plugins, func(a, b pluginDir) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// readRepoSettings gives the ids of the plugins that DIR's
// .claude/settings.json enables, sorted, and the source of each
// marketplace that it declares. With no settings file, it gives none.
func readRepoSettings(dir string) ([]string, map[string]marketplaceSource, error) {
	var settings struct {
		EnabledPlugins         map[string]any `json:"enabledPlugins"`
		ExtraKnownMarketplaces map[string]struct {
			Source marketplaceSource `json:"source"`
		} `json:"extraKnownMarketplaces"`
	}
	b, err := os.ReadFile(filepath.Join(dir, ".claude", "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &settings)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read .claude/settings.json: %w", err)
	}
	var ids []string
	for id, on := range settings.EnabledPlugins {
		if on == true {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	declared := map[string]marketplaceSource{}
	for name, m := range settings.ExtraKnownMarketplaces {
		declared[name] = m.Source
	}
	return ids, declared, nil
}

// cachePlan is the plugins that the plugin cache gives, and their
// marketplaces.
type cachePlan struct {
	ids []string
	// sources has the source of each marketplace, with the path of a
	// directory or file source made absolute. It is the key of the cache
	// entry.
	sources map[string]marketplaceSource
	// adds has the argument of claude plugin marketplace add of each
	// marketplace: "" for a builtin marketplace.
	adds map[string]string
}

// planPlugins puts the image's solidtrace plugin in out, and each id that
// it cannot give in out's failures. It gives the plan of the other ids.
func planPlugins(ids []string, declared map[string]marketplaceSource, dir, image string,
	out *repoPluginsOutput) cachePlan {
	plan := cachePlan{sources: map[string]marketplaceSource{}, adds: map[string]string{}}
	for _, id := range ids {
		name, marketplace, ok := strings.Cut(id, "@")
		if !ok || name == "" || marketplace == "" || strings.HasPrefix(id, "-") {
			out.fail(id, errors.New("it is not a plugin id of the form name@marketplace"))
			continue
		}
		if id == pluginID {
			folder := filepath.Join(image, filepath.Dir(filepath.Dir(PluginManifest)))
			if _, err := os.Stat(folder); err != nil {
				out.fail(id, fmt.Errorf("the image has no solidtrace plugin: %w", err))
			} else {
				out.Plugins = append(out.Plugins, pluginDir{ID: id, Dir: folder})
			}
			continue
		}
		source, ok := declared[marketplace]
		if !ok {
			source, ok = implicitMarketplaces[marketplace]
		}
		if !ok {
			out.fail(id, fmt.Errorf("the marketplace %s is not in extraKnownMarketplaces", marketplace))
			continue
		}
		arg, err := source.addArg(dir)
		if err != nil {
			out.fail(id, err)
			continue
		}
		if source.Source == "directory" || source.Source == "file" {
			source.Path = arg
		}
		plan.sources[marketplace], plan.adds[marketplace] = source, arg
		plan.ids = append(plan.ids, id)
	}
	return plan
}

// collectCached puts the folder of each plugin of the plan in out, from
// the cache entry of the plan's marketplaces. When a plugin is not in the
// entry, it fills the entry first.
func collectCached(ctx context.Context, claude, dir, cache string, plan cachePlan, out *repoPluginsOutput) {
	// The key changes with a marketplace's source, not with its commits.
	key, _ := json.Marshal(plan.sources)
	sum := sha256.Sum256(key)
	entry := filepath.Join(cache, "claude-plugins", hex.EncodeToString(sum[:8]))
	record := readPluginRecord(entry)
	var installErrs map[string]error
	var fillErr error
	if slices.ContainsFunc(plan.ids, func(id string) bool { return !exists(record.Plugins[id]) }) {
		record, installErrs, fillErr = fillPluginCache(ctx, claude, dir, entry, plan)
	}
	for _, id := range plan.ids {
		folder := record.Plugins[id]
		switch {
		case exists(folder):
			out.Plugins = append(out.Plugins, pluginDir{ID: id, Dir: folder})
		case installErrs[id] != nil:
			out.fail(id, installErrs[id])
		case fillErr != nil:
			out.fail(id, fillErr)
		case folder == "":
			out.fail(id, errors.New("claude plugin install recorded no folder for it"))
		default:
			out.fail(id, fmt.Errorf("its folder %s is not there", folder))
		}
	}
}

// fillPluginCache installs each plugin of the plan that the entry does not
// have into the entry's configuration, with the lock of the entry, so that
// one Execution fills it and the others wait. It records the folder of
// each plugin that the configuration has, and gives that record, the error
// of each plugin that did not install, and an error of the whole fill.
func fillPluginCache(ctx context.Context, claude, dir, entry string, plan cachePlan) (pluginRecord,
	map[string]error, error) {
	unlock, err := lockEntry(ctx, entry)
	if err != nil {
		return readPluginRecord(entry), nil, err
	}
	defer unlock()
	record := readPluginRecord(entry)
	config := filepath.Join(entry, "config")
	addErrs := map[string]error{}
	installErrs := map[string]error{}
	for _, id := range plan.ids {
		if exists(record.Plugins[id]) {
			continue
		}
		_, marketplace, _ := strings.Cut(id, "@")
		addErr, added := addErrs[marketplace]
		if !added && plan.adds[marketplace] != "" {
			_, addErr = runClaude(ctx, claude, dir, config, "plugin", "marketplace", "add", plan.adds[marketplace])
			addErrs[marketplace] = addErr
		}
		if addErr != nil {
			installErrs[id] = addErr
		} else if _, err := runClaude(ctx, claude, dir, config, "plugin", "install", id); err != nil {
			installErrs[id] = err
		}
	}
	installed, err := listInstalled(ctx, claude, dir, config)
	if err != nil {
		return record, installErrs, err
	}
	maps.Copy(record.Plugins, installed)
	b, _ := json.Marshal(record)
	if err := writeFileAtomic(filepath.Join(entry, "plugins.json"), b); err != nil {
		fmt.Fprintln(os.Stderr, "wrapper repo-plugins: record the plugin cache:", err)
	}
	return record, installErrs, nil
}

// runClaude runs claude in dir with the configuration config, and gives
// its stdout. claude has a process group of its own. At the end, the
// group is killed, and runClaude waits until the group is gone: no child
// of claude (git) writes in the cache after the fill frees the lock.
func runClaude(ctx context.Context, claude, dir, config string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, claude, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+config)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var stdout, out bytes.Buffer
	cmd.Stdout, cmd.Stderr = io.MultiWriter(&stdout, &out), &out
	err := cmd.Run()
	if cmd.Process != nil {
		killGroup(cmd.Process.Pid)
	}
	if err != nil {
		return nil, fmt.Errorf("claude %s: %v: %s", strings.Join(args, " "), cmp.Or(ctx.Err(), err),
			lastLines(out.String(), 3))
	}
	return stdout.Bytes(), nil
}

// killGroup kills the process group pgid, and waits until the group has
// no process, for groupWait at most.
func killGroup(pgid int) {
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	for deadline := time.Now().Add(groupWait); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
			return
		}
	}
}

// listInstalled gives the folder of each plugin of the configuration.
func listInstalled(ctx context.Context, claude, dir, config string) (map[string]string, error) {
	out, err := runClaude(ctx, claude, dir, config, "plugin", "list", "--json")
	if err != nil {
		return nil, err
	}
	return parsePluginList(out)
}

// parsePluginList reads the output of claude plugin list --json. A plugin
// of a directory marketplace loads from that folder (readFromFolder), so a
// marketplace in the repository gives the Run's own files.
func parsePluginList(b []byte) (map[string]string, error) {
	var listed []struct {
		ID             string `json:"id"`
		InstallPath    string `json:"installPath"`
		ReadFromFolder string `json:"readFromFolder"`
	}
	if err := json.Unmarshal(b, &listed); err != nil {
		return nil, fmt.Errorf("read claude plugin list --json: %w", err)
	}
	folders := map[string]string{}
	for _, p := range listed {
		folders[p.ID] = cmp.Or(p.ReadFromFolder, p.InstallPath)
	}
	return folders, nil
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
	if err := lockWithin(ctx, f); err != nil {
		f.Close()
		if errors.Is(err, errLockHeld) {
			return nil, errors.New("another Execution fills the plugin cache, and it did not end in time")
		}
		return nil, fmt.Errorf("lock the plugin cache: %w", err)
	}
	return func() { f.Close() }, nil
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
	var found repoPluginsOutput
	if err == nil {
		err = json.Unmarshal(out.Bytes(), &found)
	}
	if err != nil {
		found = repoPluginsOutput{}
		found.fail(dispatcherapi.AllPlugins, fmt.Errorf("find the repository's plugins: %w", err))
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
		if f.Plugin == dispatcherapi.AllPlugins {
			fmt.Fprintf(e.log, "wrapper: warning: no plugin of the repository loads: %s\n", f.Reason)
		} else {
			fmt.Fprintf(e.log, "wrapper: warning: the plugin %s does not load: %s\n", f.Plugin, f.Reason)
		}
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
