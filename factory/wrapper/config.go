package wrapper

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	EnvDispatcherURL = "WRAPPER_DISPATCHER_URL"
	EnvExecution     = "WRAPPER_EXECUTION_ID"
	EnvIdentityFile  = "WRAPPER_IDENTITY_FILE"
	// EnvDir is the Execution's directory: it holds secrets/, the upload
	// state and the agent's socket (default: the working directory). When
	// it is not there, the wrapper makes it (0711) in its parent. The run
	// user must be able to search it and each parent, and must not be able
	// to change them (root owns them), or the wrapper stops. A Nomad task's
	// directory is not such a directory: Nomad's data_dir is 0700. So the
	// Nomad Runner names one under nomadrunner.DefaultExecutionsDir.
	EnvDir           = "WRAPPER_DIR"
	EnvHarness       = "WRAPPER_HARNESS"
	EnvDocker        = "WRAPPER_DOCKER"
	EnvWorkspace     = "WRAPPER_WORKSPACE"
	EnvHome          = "WRAPPER_HOME"
	EnvMount         = "WRAPPER_MOUNT"
	EnvCache         = "WRAPPER_CACHE"
	EnvUploadEvery   = "WRAPPER_UPLOAD_EVERY"
	EnvMachineNotice = "WRAPPER_MACHINE_NOTICE"
	EnvMetadataURL   = "WRAPPER_METADATA_URL"
	EnvClockFile     = "WRAPPER_CLOCK_FILE"
	EnvHC            = "WRAPPER_HC"
	// EnvClaudeTemplate is the image's template of .claude.json (default
	// /etc/factory/claude.json): the take-over puts its keys in the run
	// user's .claude.json, so that Claude Code shows no first-run dialog.
	EnvClaudeTemplate = "WRAPPER_CLAUDE_TEMPLATE"
	// EnvPluginMarketplace is the image's folder of the SolidTrace
	// marketplace (default /opt/solidtrace/marketplace): a dev environment
	// installs the solidtrace plugin from it.
	EnvPluginMarketplace = "WRAPPER_PLUGIN_MARKETPLACE"
	EnvMachineRoot       = "WRAPPER_MACHINE_ROOT"
	// EnvVector is the Vector program that sends the Run Logs of an
	// Execution with Task.Logs. "": the Execution sends none, and a Run
	// event says why.
	EnvVector = "WRAPPER_VECTOR"
)

const limitEvery = time.Second

const testLimitEvery = 20 * time.Millisecond

type config struct {
	dispatcherURL, execution, identityFile, dir, harness, docker string
	vector                                                       string
	workspace, home, cache                                       string
	claudeConfig, projectName                                    string
	claudeTemplate, pluginMarketplace                            string
	uploadEvery                                                  time.Duration
	machineNotice, metadataURL                                   string
	clock                                                        func() time.Time
	limitEvery                                                   time.Duration
	hc                                                           string
	machine                                                      machine
	mount                                                        string
}

func fileClock(path string) (func() time.Time, error) {
	read := func() (time.Time, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return time.Time{}, err
		}
		return time.Parse(time.RFC3339Nano, strings.TrimSpace(string(b)))
	}
	last, err := read()
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		if t, err := read(); err == nil {
			last = t
		}
		return last
	}, nil
}

func loadConfig(getenv func(string) string) (config, error) {
	c := config{
		dispatcherURL:     strings.TrimRight(getenv(EnvDispatcherURL), "/"),
		execution:         getenv(EnvExecution),
		identityFile:      getenv(EnvIdentityFile),
		dir:               getenv(EnvDir),
		harness:           getenv(EnvHarness),
		docker:            getenv(EnvDocker),
		vector:            getenv(EnvVector),
		workspace:         getenv(EnvWorkspace),
		home:              getenv(EnvHome),
		cache:             getenv(EnvCache),
		claudeConfig:      getenv("CLAUDE_CONFIG_DIR"),
		projectName:       getenv("CLAUDE_CODE_PROJECT_DIR_NAME"),
		uploadEvery:       uploadEvery,
		machineNotice:     getenv(EnvMachineNotice),
		metadataURL:       getenv(EnvMetadataURL),
		clock:             time.Now,
		limitEvery:        limitEvery,
		hc:                getenv(EnvHC),
		claudeTemplate:    getenv(EnvClaudeTemplate),
		pluginMarketplace: cmp.Or(getenv(EnvPluginMarketplace), defaultPluginMarketplace),
		machine:           machineAt(getenv(EnvMachineRoot)),
		mount:             cmp.Or(getenv(EnvMount), "mount"),
	}
	if c.hc == "" {
		c.hc = "hc"
	}
	for _, d := range []struct {
		value *string
		def   string
	}{{&c.workspace, "/workspace"}, {&c.home, "/home/agent"}, {&c.cache, "/var/cache/factory"}} {
		if *d.value == "" {
			*d.value = d.def
		}
		*d.value = filepath.Clean(*d.value)
	}
	var problems []string
	for _, d := range []struct{ value, name string }{{c.workspace, EnvWorkspace}, {c.home, EnvHome}, {c.cache, EnvCache}} {
		if !filepath.IsAbs(d.value) || d.value == "/" {
			problems = append(problems, d.name+" must be an absolute path that is not /, not "+d.value)
		}
	}
	within := func(a, b string) bool { return a == b || strings.HasPrefix(a, b+"/") }
	if within(c.workspace, c.home) || within(c.home, c.workspace) || within(c.cache, c.home) ||
		within(c.cache, c.workspace) || within(c.home, c.cache) || within(c.workspace, c.cache) {
		problems = append(problems, EnvWorkspace+", "+EnvHome+" and "+EnvCache+" must be separate folders, none in another")
	}
	if path := getenv(EnvClockFile); path != "" {
		clock, err := fileClock(path)
		if err != nil {
			problems = append(problems, EnvClockFile+" must name a file with an RFC 3339 time: "+err.Error())
		}
		c.clock, c.limitEvery = clock, testLimitEvery
	}
	if c.dispatcherURL == "" {
		problems = append(problems, EnvDispatcherURL+" is not set")
	}
	if c.execution == "" {
		problems = append(problems, EnvExecution+" is not set")
	}
	if c.identityFile == "" {
		problems = append(problems, EnvIdentityFile+" is not set")
	}
	if every := getenv(EnvUploadEvery); every != "" {
		d, err := time.ParseDuration(every)
		if err != nil || d <= 0 {
			problems = append(problems, EnvUploadEvery+" must be a duration such as 5s, not "+every)
		}
		c.uploadEvery = d
	}
	switch c.machineNotice {
	case "":
		c.machineNotice = noticeGCE
	case noticeGCE, noticeNone:
	default:
		problems = append(problems, EnvMachineNotice+" must be gce or none, not "+c.machineNotice)
	}
	if c.metadataURL == "" {
		c.metadataURL = defaultMetadataURL
	}
	if strings.ContainsAny(c.projectName, "/\x00") || c.projectName == "." || c.projectName == ".." {
		problems = append(problems, "CLAUDE_CODE_PROJECT_DIR_NAME must be one directory name, not "+c.projectName)
	}
	if len(problems) > 0 {
		return c, errors.New("the wrapper's configuration is not complete: " + strings.Join(problems, "; "))
	}
	if c.dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return c, err
		}
		c.dir = wd
	}
	if dir := filepath.Clean(c.dir); within(dir, c.workspace) {
		return c, fmt.Errorf("the wrapper's configuration is not complete: %s (%s) must not be in %s (%s): "+
			"the secret files and the wrapper's state files are never in a checkout", EnvDir, dir, EnvWorkspace, c.workspace)
	}
	if c.harness == "" {
		c.harness = "claude"
	}
	if c.claudeConfig == "" {
		c.claudeConfig = filepath.Join(c.home, ".claude")
	}
	if c.claudeTemplate == "" {
		c.claudeTemplate = "/etc/factory/claude.json"
	}
	return c, nil
}

func (c config) makeDir() error {
	err := os.Mkdir(c.dir, 0o711)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("make the Execution's directory (%s): %w", EnvDir, err)
	}
	return os.Chmod(c.dir, 0o711)
}

func (c config) checkout(repository string) string { return filepath.Join(c.workspace, repository) }

func (c config) gitConfig() string { return filepath.Join(c.home, ".gitconfig") }

func (c config) factoryGitConfig() string { return filepath.Join(c.home, ".gitconfig.factory") }

func (c config) secrets() string { return filepath.Join(c.dir, "secrets") }

// claudeToken is the file of the Personal Claude token of the person who
// started a dev environment.
func (c config) claudeToken() string { return filepath.Join(c.secrets(), "claude-token") }

// tokenFile is the file of the Dev environment token of the person who
// started a dev environment (dispatcherapi.DevEnvironmentToken, as JSON).
func (c config) tokenFile() string { return filepath.Join(c.secrets(), "solidtrace-token") }

func (c config) environmentSetupLog() string { return filepath.Join(c.dir, "environment-setup.log") }
func (c config) socket() string              { return filepath.Join(c.dir, "agent.sock") }

func (c config) runState() string        { return filepath.Join(c.dir, "run-state.json") }
func (c config) harnessSettings() string { return filepath.Join(c.dir, "harness-settings.json") }

func (c config) memoryDir() string { return filepath.Join(c.home, "factory-memory") }

func (c config) projectDir() string { return filepath.Join(c.claudeConfig, "projects", c.projectName) }

func (c config) uploadState() string { return filepath.Join(c.dir, "uploads") }

func (c config) vectorConfig() string { return filepath.Join(c.secrets(), "vector.json") }

func (c config) vectorData() string { return filepath.Join(c.dir, "vector-"+c.execution) }
