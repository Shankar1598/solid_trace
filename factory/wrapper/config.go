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

// The names of the wrapper's configuration in its environment. The Runner
// sets them (the Nomad job template, ticket 43). The harness never gets a
// name that starts with WRAPPER_.
const (
	// EnvDispatcherURL is the Dispatcher's private listener.
	EnvDispatcherURL = "WRAPPER_DISPATCHER_URL"
	// EnvExecution is the Execution's id, from the dispatch.
	EnvExecution = "WRAPPER_EXECUTION_ID"
	// EnvIdentityFile is the file that holds the workload identity JWT.
	// The JWT has an exp, so the Runner must renew it in this file (Nomad:
	// an identity with file = true and a ttl). The wrapper reads the file
	// on each call.
	EnvIdentityFile = "WRAPPER_IDENTITY_FILE"
	// EnvDir is the Execution's directory: it holds secrets/, the upload
	// state and the agent's socket (default: the working directory). When
	// it is not there, the wrapper makes it (0711) in its parent. The run
	// user must be able to search it and each parent, and must not be able
	// to change them (root owns them), or the wrapper stops. A Nomad task's
	// directory is not such a directory: Nomad's data_dir is 0700. So the
	// Nomad Runner names one under nomadrunner.DefaultExecutionsDir.
	EnvDir = "WRAPPER_DIR"
	// EnvHarness is the harness program (default claude).
	EnvHarness = "WRAPPER_HARNESS"
	// EnvDocker is the docker program of the end's container step, which
	// kills each running container of the machine. Only an agent machine
	// sets it (the Nomad Runner's job sets docker). With no value, or a
	// program that is not there, the step is skipped: a wrapper on another
	// machine, such as a test on a dev box, never kills its containers.
	EnvDocker = "WRAPPER_DOCKER"
	// EnvWorkspace is the folder of the checkouts (default /workspace). A
	// repository's checkout is <workspace>/<host>/<workspace>/<name> on
	// each machine, so that a resume finds the same path. The end deletes
	// the folder, except at the end of a dev environment: the VM's disk
	// keeps it.
	EnvWorkspace = "WRAPPER_WORKSPACE"
	// EnvHome is the run user's home (default /home/agent): HOME, the git
	// configuration and CLAUDE_CONFIG_DIR (<home>/.claude). The end
	// deletes it, except at the end of a dev environment.
	EnvHome = "WRAPPER_HOME"
	// EnvPreviousDisk is where the VM of a dev environment has the kept
	// disk of an earlier VM (dispatcherapi.Task.PreviousDisk): a block
	// device, which the wrapper mounts read only, or a folder, which it
	// binds read only (default /dev/disk/by-id/google-previous-part1: the root partition of
	// the disk with the device name previous, on Google Cloud). The
	// wrapper mounts it at <home>/previous.
	EnvPreviousDisk = "WRAPPER_PREVIOUS_DISK"
	// EnvMount is the mount program (default mount). A test gives a fake
	// one.
	EnvMount = "WRAPPER_MOUNT"
	// EnvCache is the caches folder (default /var/cache/factory), the
	// harness's XDG_CACHE_HOME. It stays after the end. The wrapper makes
	// the workspace, the home and the caches folder for the run user.
	EnvCache = "WRAPPER_CACHE"
	// EnvUploadEvery is how often the wrapper uploads the Run's Agent
	// sessions during the Execution, as a Go duration (default 5s).
	EnvUploadEvery = "WRAPPER_UPLOAD_EVERY"
	// EnvMachineNotice is the Machine notice: gce (the default), GCE's
	// instance/preempted, or none, for a machine that has no such signal.
	EnvMachineNotice = "WRAPPER_MACHINE_NOTICE"
	// EnvMetadataURL is the GCE metadata server's computeMetadata/v1/ root
	// (default http://metadata.google.internal/computeMetadata/v1/).
	EnvMetadataURL = "WRAPPER_METADATA_URL"
	// EnvClockFile is for tests only: a file that holds the time (RFC
	// 3339). The wrapper's limits then read their clock from it, and the
	// wrapper checks them every 20 ms, not every second.
	EnvClockFile = "WRAPPER_CLOCK_FILE"
	// EnvVM is the name of the machine that the wrapper runs on, as a
	// person reaches it (default: the host name). The Nomad Runner sets
	// the Nomad node's name.
	EnvVM = "WRAPPER_VM"
	// EnvTakeOverAttach is the Take-over setting: the command that
	// attaches a person to a take-over on this machine, with {vm} and
	// {run_user} in it (default DefaultTakeOverAttach).
	EnvTakeOverAttach = "WRAPPER_TAKE_OVER_ATTACH"
	// EnvHC is the hc program of the take-over (default hc). A test gives
	// a fake one: no test may reach the hc of the dev box.
	EnvHC = "WRAPPER_HC"
	// EnvClaudeTemplate is the image's template of .claude.json (default
	// /etc/factory/claude.json): the take-over puts its keys in the run
	// user's .claude.json, so that Claude Code shows no first-run dialog.
	EnvClaudeTemplate = "WRAPPER_CLAUDE_TEMPLATE"
	// EnvMachineRoot is for tests only: the folder that holds the proc/,
	// dev/ and run/utmp that a dev environment's idle rule reads, and
	// where its warnings go (default /).
	EnvMachineRoot = "WRAPPER_MACHINE_ROOT"
)

// DefaultTakeOverAttach is the attach command when the Take-over setting
// is not set: ssh to the machine, then hc connect as the run user. The
// first team's VMs use ssh through IAP; the local factory stack uses
// docker exec (factory/local/README.md).
const DefaultTakeOverAttach = "ssh {vm} sudo -u {run_user} hc connect"

// limitEvery is how often the wrapper checks the Execution's limits.
const limitEvery = time.Second

// testLimitEvery is limitEvery with a clock file.
const testLimitEvery = 20 * time.Millisecond

// config is the wrapper's configuration.
type config struct {
	dispatcherURL, execution, identityFile, dir, harness, docker string
	workspace, home, cache                                       string
	// claudeConfig and projectName are the harness's CLAUDE_CONFIG_DIR
	// (default <home>/.claude) and CLAUDE_CODE_PROJECT_DIR_NAME (default
	// projectDirName of the task's repository, which Main sets): the
	// wrapper uploads the Agent sessions under
	// <claudeConfig>/projects/<projectName>.
	claudeConfig, projectName string
	// claudeTemplate is the image's template of .claude.json
	// (EnvClaudeTemplate).
	claudeTemplate string
	uploadEvery    time.Duration
	// machineNotice is gce or none; metadataURL is GCE's metadata root.
	machineNotice, metadataURL string
	// clock is the clock of the limits, and limitEvery how often the
	// wrapper checks them.
	clock      func() time.Time
	limitEvery time.Duration
	// vm, attach and hc are the take-over's: the machine's name, the
	// attach command's template, and the hc program.
	vm, attach, hc string
	// machine is where a dev environment's idle rule sees the people on
	// the machine (EnvMachineRoot).
	machine machine
	// previousDisk and mount are EnvPreviousDisk and EnvMount.
	previousDisk, mount string
}

// previousDir is where a dev environment mounts the kept disk of an
// earlier VM: ~/previous of the run user.
func (c config) previousDir() string { return filepath.Join(c.home, "previous") }

// attachCommand is the command that attaches a person to a take-over of
// this machine, as the run user.
func (c config) attachCommand(runUser string) string {
	return strings.NewReplacer("{vm}", c.vm, "{run_user}", runUser).Replace(c.attach)
}

// fileClock is a clock that reads the time from path. When the file
// cannot be read, it gives the last time that it read.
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
		dispatcherURL:  strings.TrimRight(getenv(EnvDispatcherURL), "/"),
		execution:      getenv(EnvExecution),
		identityFile:   getenv(EnvIdentityFile),
		dir:            getenv(EnvDir),
		harness:        getenv(EnvHarness),
		docker:         getenv(EnvDocker),
		workspace:      getenv(EnvWorkspace),
		home:           getenv(EnvHome),
		cache:          getenv(EnvCache),
		claudeConfig:   getenv("CLAUDE_CONFIG_DIR"),
		projectName:    getenv("CLAUDE_CODE_PROJECT_DIR_NAME"),
		uploadEvery:    uploadEvery,
		machineNotice:  getenv(EnvMachineNotice),
		metadataURL:    getenv(EnvMetadataURL),
		clock:          time.Now,
		limitEvery:     limitEvery,
		vm:             getenv(EnvVM),
		attach:         getenv(EnvTakeOverAttach),
		hc:             getenv(EnvHC),
		claudeTemplate: getenv(EnvClaudeTemplate),
		machine:        machineAt(getenv(EnvMachineRoot)),
		previousDisk:   cmp.Or(getenv(EnvPreviousDisk), "/dev/disk/by-id/google-previous-part1"),
		mount:          cmp.Or(getenv(EnvMount), "mount"),
	}
	if c.vm == "" {
		c.vm, _ = os.Hostname()
	}
	if c.attach == "" {
		c.attach = DefaultTakeOverAttach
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
	// The end deletes the workspace and the home: each must be a folder of
	// its own, never the root.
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
	// The hard rule of the work-in-progress save: the secret files and
	// the wrapper's state files are outside the checkouts.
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

// makeDir makes the Execution's directory when it is not there: root's,
// and the run user can only search it.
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

// checkout is the fixed checkout path of a repository (host/workspace/name).
func (c config) checkout(repository string) string { return filepath.Join(c.workspace, repository) }

// gitConfig is the run user's git configuration: the credential helper
// and the ssh rewrite. It is outside the checkout.
func (c config) gitConfig() string { return filepath.Join(c.home, ".gitconfig") }

func (c config) secrets() string { return filepath.Join(c.dir, "secrets") }

// environmentSetupLog is the output of a dev environment's setup command
// and of the background work that it started. Root owns it; the run user
// can read it.
func (c config) environmentSetupLog() string { return filepath.Join(c.dir, "environment-setup.log") }
func (c config) socket() string              { return filepath.Join(c.dir, "agent.sock") }

// runState is the file that the wrapper and the Stop hook share, and
// harnessSettings the harness's --settings file, which installs the hook.
// Both are outside the checkout.
func (c config) runState() string        { return filepath.Join(c.dir, "run-state.json") }
func (c config) harnessSettings() string { return filepath.Join(c.dir, "harness-settings.json") }

// memoryDir is the folder of the Factory memory: Claude Code's
// autoMemoryDirectory. It is in the run user's home, outside the project
// directory, so the upload of the Agent session does not send it.
func (c config) memoryDir() string { return filepath.Join(c.home, "factory-memory") }

// projectDir is the Claude Code project directory of the Run: its Agent
// sessions and its artifacts/.
func (c config) projectDir() string { return filepath.Join(c.claudeConfig, "projects", c.projectName) }

// uploadState holds what the uploads saw of each file. The agent never
// writes it.
func (c config) uploadState() string { return filepath.Join(c.dir, "uploads") }
