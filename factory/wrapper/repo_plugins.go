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

const RepoPluginsCommand = "repo-plugins"

const repoPluginsWait = 2 * time.Minute

const groupWait = 5 * time.Second

const builtinSource = "builtin"

var implicitMarketplaces = map[string]marketplaceSource{
	"claude-plugins-official":    {Source: "github", Repo: "anthropics/claude-plugins-official"},
	"anthropic-plugin-directory": {Source: builtinSource},
}

type marketplaceSource struct {
	Source string `json:"source"`
	Repo   string `json:"repo,omitempty"`
	URL    string `json:"url,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Path   string `json:"path,omitempty"`
}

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

type repoPluginsOutput struct {
	Plugins []pluginDir                   `json:"plugins"`
	Failed  []dispatcherapi.PluginFailure `json:"failed"`
}

func (o *repoPluginsOutput) fail(id string, err error) {
	o.Failed = append(o.Failed, dispatcherapi.PluginFailure{Plugin: id, Reason: err.Error()})
}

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

type cachePlan struct {
	ids     []string
	sources map[string]marketplaceSource
	adds    map[string]string
}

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

func collectCached(ctx context.Context, claude, dir, cache string, plan cachePlan, out *repoPluginsOutput) {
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
	if err := replaceFile(filepath.Join(entry, "plugins.json"), b, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "wrapper repo-plugins: record the plugin cache:", err)
	}
	return record, installErrs, nil
}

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

func killGroup(pgid int) {
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	for deadline := time.Now().Add(groupWait); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
			return
		}
	}
}

func listInstalled(ctx context.Context, claude, dir, config string) (map[string]string, error) {
	out, err := runClaude(ctx, claude, dir, config, "plugin", "list", "--json")
	if err != nil {
		return nil, err
	}
	return parsePluginList(out)
}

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

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// loadRepoPlugins passes the account's token: a Directory plugin needs the sign-in.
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

func (e *execution) pluginArgs() []string {
	var args []string
	for _, dir := range e.pluginDirs {
		args = append(args, "--plugin-dir", dir)
	}
	return args
}
