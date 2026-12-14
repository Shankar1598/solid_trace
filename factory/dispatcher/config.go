package dispatcher

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/solidtrace/factory/forge"
)

type Config struct {
	SolidTraceURL         string
	SolidTraceIngestURL   string
	SolidTraceToken       string
	Database              string
	EncryptionKey         string
	Listen                string
	WebhookListen         string
	WebhookURL            string
	SenderStartsPerMinute int
	SenderActiveRuns      int
	BitbucketAPIURL       string
	BitbucketGitURL       string
	GitHubAPIURL          string
	GitHubGitURL          string
	LinearAPIURL          string
	NotionAPIURL          string
	WIPRefs               string
	AtAccountLimit        string

	NomadAddress       string
	NomadToken         string
	NomadNamespace     string
	MachineKinds       []MachineKind
	DefaultMachineKind string
	WrapperURL         string
	WrapperCommand     string
	VMSSH              string

	SquidAllowlist   string
	DefaultAllowlist string
	SquidReload      string

	EnvironmentCreate     string
	EnvironmentDelete     string
	EnvironmentDiskDelete string
	EnvironmentDiskKeep   time.Duration
	EnvironmentReturnWait time.Duration
	EnvironmentStartWait  time.Duration

	ScheduleMinInterval time.Duration

	CheckpointInterval time.Duration

	TriggerWord string

	scheduleMinIntervalProblem string
	checkpointIntervalProblem  string
	returnWaitProblem          string
	startWaitProblem           string
	diskKeepProblem            string
	takeOverAttach             string
	machineKindsProblem        string
	limitProblems              []string
}

const (
	DefaultSenderStartsPerMinute = 10
	DefaultSenderActiveRuns      = 5
)

func parseLimit(name, value string) (int, string) {
	if strings.TrimSpace(value) == "" {
		return 0, ""
	}
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < 1 {
		return 0, name + " must be a whole number of 1 or more, not " + fmt.Sprintf("%q", value)
	}
	return n, ""
}

func parseMachineKinds(list string) ([]MachineKind, string) {
	var kinds []MachineKind
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		k, ok := parseMachineKind(item)
		if !ok {
			return nil, EnvMachineKinds + " must be a list of name=memory in MB (an agent kind) or " +
				"name=memory:environment:max (an environment kind and its maximum of environments), such as " +
				"standard=12288,dev-us-east1=30000:environment:15, with each name a Nomad node pool; " +
				fmt.Sprintf("%q is not", item)
		}
		for _, other := range kinds {
			if other.Name == k.Name {
				return nil, EnvMachineKinds + " names the kind " + fmt.Sprintf("%q", k.Name) + " twice"
			}
		}
		kinds = append(kinds, k)
	}
	return kinds, ""
}

func parseMachineKind(item string) (MachineKind, bool) {
	name, value, _ := strings.Cut(item, "=")
	name = strings.TrimSpace(name)
	parts := strings.Split(value, ":")
	mb, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if !nodePoolName.MatchString(name) || err != nil || mb <= 0 {
		return MachineKind{}, false
	}
	k := MachineKind{Name: name, MemoryMB: mb}
	switch {
	case len(parts) == 1:
		return k, true
	case len(parts) == 3 && strings.TrimSpace(parts[1]) == PurposeEnvironment.String():
		k.Purpose = PurposeEnvironment
		k.Max, err = strconv.Atoi(strings.TrimSpace(parts[2]))
		return k, err == nil && k.Max > 0
	}
	return MachineKind{}, false
}

var nodePoolName = regexp.MustCompile(`^[a-zA-Z0-9-_]{1,128}$`)

func (c Config) MachineKind(name string) (MachineKind, bool) {
	return FindMachineKind(c.MachineKinds, c.DefaultMachineKind, name)
}

func FindMachineKind(kinds []MachineKind, defaultName, name string) (MachineKind, bool) {
	if name == "" {
		name = defaultName
	}
	for _, k := range kinds {
		if k.Name == name || (name == "" && k.Purpose == PurposeAgent) {
			return k, true
		}
	}
	return MachineKind{}, false
}

func (c Config) machineKindNames(p MachinePurpose) []string {
	var names []string
	for _, k := range c.MachineKinds {
		if k.Purpose == p {
			names = append(names, k.Name)
		}
	}
	return names
}

type MachineKind struct {
	Name     string
	MemoryMB int
	Purpose  MachinePurpose
	Max      int
}

type MachinePurpose int

const (
	PurposeAgent MachinePurpose = iota
	PurposeEnvironment
)

func (p MachinePurpose) String() string {
	if p == PurposeEnvironment {
		return "environment"
	}
	return "agent"
}

const DefaultWrapperCommand = "/usr/local/bin/factory-wrapper"

const (
	EnvConfigFile            = "DISPATCHER_CONFIG"
	EnvSolidTraceURL         = "DISPATCHER_SOLIDTRACE_URL"
	EnvSolidTraceToken       = "DISPATCHER_SOLIDTRACE_TOKEN"
	EnvIngestURL             = "DISPATCHER_SOLIDTRACE_INGEST_URL"
	EnvDatabase              = "DISPATCHER_DATABASE"
	EnvEncryptionKey         = "DISPATCHER_ENCRYPTION_KEY"
	EnvListen                = "DISPATCHER_LISTEN"
	EnvWebhookListen         = "DISPATCHER_WEBHOOK_LISTEN"
	EnvWebhookURL            = "DISPATCHER_WEBHOOK_URL"
	EnvBitbucketAPIURL       = "DISPATCHER_BITBUCKET_API_URL"
	EnvBitbucketGitURL       = "DISPATCHER_BITBUCKET_GIT_URL"
	EnvGitHubAPIURL          = "DISPATCHER_GITHUB_API_URL"
	EnvGitHubGitURL          = "DISPATCHER_GITHUB_GIT_URL"
	EnvLinearAPIURL          = "DISPATCHER_LINEAR_API_URL"
	EnvNotionAPIURL          = "DISPATCHER_NOTION_API_URL"
	EnvWIPRefs               = "DISPATCHER_WIP_REFS"
	EnvNomadAddress          = "DISPATCHER_NOMAD_ADDR"
	EnvNomadToken            = "DISPATCHER_NOMAD_TOKEN"
	EnvNomadNamespace        = "DISPATCHER_NOMAD_NAMESPACE"
	EnvMachineKinds          = "DISPATCHER_MACHINE_KINDS"
	EnvDefaultMachineKind    = "DISPATCHER_DEFAULT_MACHINE_KIND"
	EnvWrapperURL            = "DISPATCHER_WRAPPER_URL"
	EnvWrapperCommand        = "DISPATCHER_WRAPPER_COMMAND"
	EnvVMSSH                 = "DISPATCHER_VM_SSH"
	EnvSquidAllowlist        = "DISPATCHER_SQUID_ALLOWLIST"
	EnvDefaultAllowlist      = "DISPATCHER_DEFAULT_ALLOWLIST"
	EnvSquidReload           = "DISPATCHER_SQUID_RELOAD"
	EnvEnvironmentCreate     = "DISPATCHER_ENVIRONMENT_CREATE"
	EnvEnvironmentDelete     = "DISPATCHER_ENVIRONMENT_DELETE"
	EnvEnvironmentReturnWait = "DISPATCHER_ENVIRONMENT_RETURN_WAIT"
	EnvEnvironmentStartWait  = "DISPATCHER_ENVIRONMENT_START_WAIT"
	EnvEnvironmentDiskDelete = "DISPATCHER_ENVIRONMENT_DISK_DELETE"
	EnvEnvironmentDiskKeep   = "DISPATCHER_ENVIRONMENT_DISK_KEEP"
	EnvScheduleMinInterval   = "DISPATCHER_SCHEDULE_MIN_INTERVAL"
	EnvCheckpointInterval    = "DISPATCHER_CHECKPOINT_INTERVAL"
	EnvTriggerWord           = "DISPATCHER_TRIGGER_WORD"
	EnvAtAccountLimit        = "DISPATCHER_AT_ACCOUNT_LIMIT"
)

const (
	AtAccountLimitSwitch = "switch"
	AtAccountLimitWait   = "wait"
)

const DefaultCheckpointInterval = 5 * time.Minute

const DefaultTriggerWord = "/agent"

func (c Config) triggerWord() string { return cmp.Or(c.TriggerWord, DefaultTriggerWord) }

// DefaultVMSSH is the VM-ssh setting when the operator sets none: the
// command prefix that reaches a VM, with {vm} and {zone} (empty off GCE).
// The Dispatcher adds the command to run there (place.commands).
const DefaultVMSSH = "ssh {vm}"

func (c Config) vmSSH() string { return cmp.Or(c.VMSSH, DefaultVMSSH) }

// envTakeOverAttach is the setting that DISPATCHER_VM_SSH replaced. A
// Dispatcher that has it refuses to start, and gives the new value.
const envTakeOverAttach = "DISPATCHER_TAKE_OVER_ATTACH"

var takeOverAttachCommand = regexp.MustCompile(`\s+(-t\s+)?sudo -u \{run_user\} hc (attach \{terminal\}|connect)$`)

func takeOverAttachProblem(old string, hasNew bool) string {
	problem := envTakeOverAttach + " is now " + EnvVMSSH + ", with no command to run on the VM: remove " +
		envTakeOverAttach
	if hasNew {
		return problem
	}
	prefix := takeOverAttachCommand.ReplaceAllString(old, "")
	if rest, ok := strings.CutPrefix(prefix, "ssh "); ok {
		// ssh reads -t, and the suffix's -t or -T, only before a "--".
		prefix = "ssh " + strings.TrimSuffix(strings.TrimPrefix(rest, "-t "), " --")
	}
	if prefix == old || vmSSHProblem(prefix) != "" {
		return problem + ", and set " + EnvVMSSH + " to its part that reaches the VM, before the command"
	}
	return problem + ", and set " + EnvVMSSH + "=" + prefix + " (the part of it that reaches the VM)"
}

func vmSSHProblem(vmSSH string) string {
	switch {
	case strings.ContainsAny(vmSSH, "\n\x00"):
		return EnvVMSSH + " must be one line"
	case strings.Contains(vmSSH, "{run_user}") || strings.Contains(vmSSH, "{terminal}"):
		return EnvVMSSH + " is only the command that reaches the VM, with {vm} and {zone}: the Dispatcher adds " +
			"the command to run there, with the run user and the terminal"
	}
	return ""
}

const (
	EnvSenderStartsPerMinute = "DISPATCHER_SENDER_STARTS_PER_MINUTE"
	EnvSenderActiveRuns      = "DISPATCHER_SENDER_ACTIVE_RUNS"
)

const DefaultScheduleMinInterval = time.Hour

func (c Config) scheduleMinInterval() time.Duration {
	if c.ScheduleMinInterval > 0 {
		return c.ScheduleMinInterval
	}
	return DefaultScheduleMinInterval
}

func (c Config) environmentReturnWait() time.Duration {
	if c.EnvironmentReturnWait > 0 {
		return c.EnvironmentReturnWait
	}
	return DefaultEnvironmentReturnWait
}

func (c Config) environmentStartWait() time.Duration {
	if c.EnvironmentStartWait > 0 {
		return c.EnvironmentStartWait
	}
	return DefaultEnvironmentStartWait
}

const DefaultListen = "127.0.0.1:7600"

func LoadConfig(path string, getenv func(string) string) (Config, error) {
	c, err := readConfig(path, getenv)
	if err != nil {
		return Config{}, err
	}
	return c, c.Check()
}

func readConfig(path string, getenv func(string) string) (Config, error) {
	values := map[string]string{}
	if path != "" {
		file, err := readConfigFile(path)
		if err != nil {
			return Config{}, err
		}
		values = file
	}
	value := func(name string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return values[name]
	}
	c := Config{
		SolidTraceURL:       strings.TrimRight(value(EnvSolidTraceURL), "/"),
		SolidTraceToken:     value(EnvSolidTraceToken),
		SolidTraceIngestURL: strings.TrimRight(value(EnvIngestURL), "/"),
		Database:            value(EnvDatabase),
		EncryptionKey:       value(EnvEncryptionKey),
		Listen:              value(EnvListen),
		WebhookListen:       value(EnvWebhookListen),
		WebhookURL:          strings.TrimRight(value(EnvWebhookURL), "/"),
		BitbucketAPIURL:     strings.TrimRight(value(EnvBitbucketAPIURL), "/"),
		BitbucketGitURL:     strings.TrimRight(value(EnvBitbucketGitURL), "/"),
		GitHubAPIURL:        strings.TrimRight(value(EnvGitHubAPIURL), "/"),
		GitHubGitURL:        strings.TrimRight(value(EnvGitHubGitURL), "/"),
		LinearAPIURL:        strings.TrimRight(value(EnvLinearAPIURL), "/"),
		NotionAPIURL:        strings.TrimRight(value(EnvNotionAPIURL), "/"),
		WIPRefs:             value(EnvWIPRefs),
		AtAccountLimit:      strings.TrimSpace(value(EnvAtAccountLimit)),

		NomadAddress:          strings.TrimRight(value(EnvNomadAddress), "/"),
		NomadToken:            value(EnvNomadToken),
		NomadNamespace:        value(EnvNomadNamespace),
		DefaultMachineKind:    value(EnvDefaultMachineKind),
		WrapperURL:            strings.TrimRight(value(EnvWrapperURL), "/"),
		WrapperCommand:        value(EnvWrapperCommand),
		VMSSH:                 value(EnvVMSSH),
		takeOverAttach:        value(envTakeOverAttach),
		SquidAllowlist:        value(EnvSquidAllowlist),
		DefaultAllowlist:      value(EnvDefaultAllowlist),
		SquidReload:           value(EnvSquidReload),
		EnvironmentCreate:     strings.TrimSpace(value(EnvEnvironmentCreate)),
		EnvironmentDelete:     strings.TrimSpace(value(EnvEnvironmentDelete)),
		TriggerWord:           strings.TrimSpace(value(EnvTriggerWord)),
		EnvironmentDiskDelete: strings.TrimSpace(value(EnvEnvironmentDiskDelete)),
	}
	c.MachineKinds, c.machineKindsProblem = parseMachineKinds(value(EnvMachineKinds))
	for _, limit := range []struct {
		name string
		into *int
	}{{EnvSenderStartsPerMinute, &c.SenderStartsPerMinute}, {EnvSenderActiveRuns, &c.SenderActiveRuns}} {
		var problem string
		if *limit.into, problem = parseLimit(limit.name, value(limit.name)); problem != "" {
			c.limitProblems = append(c.limitProblems, problem)
		}
	}
	if v := value(EnvScheduleMinInterval); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			c.scheduleMinIntervalProblem = EnvScheduleMinInterval + " (the shortest time between two fire times " +
				"of a schedule) must be a duration such as 1h or 30m, not " + fmt.Sprintf("%q", v)
		}
		c.ScheduleMinInterval = d
	}
	if v := value(EnvEnvironmentReturnWait); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			c.returnWaitProblem = EnvEnvironmentReturnWait + " (how long a dev environment waits for its lost VM " +
				"to come back) must be a duration such as 15m, not " + fmt.Sprintf("%q", v)
		}
		c.EnvironmentReturnWait = d
	}
	if v := value(EnvEnvironmentStartWait); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			c.startWaitProblem = EnvEnvironmentStartWait + " (how long a dev environment waits for its first VM " +
				"to join) must be a duration such as 30m, not " + fmt.Sprintf("%q", v)
		}
		c.EnvironmentStartWait = d
	}
	if v := value(EnvEnvironmentDiskKeep); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			c.diskKeepProblem = EnvEnvironmentDiskKeep + " (how long the Dispatcher keeps a data disk that no VM has " +
				"after its last use) must be a duration such as 720h, not " + fmt.Sprintf("%q", v)
		}
		c.EnvironmentDiskKeep = d
	}
	c.CheckpointInterval = DefaultCheckpointInterval
	if v := value(EnvCheckpointInterval); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 || d%time.Second != 0 {
			c.checkpointIntervalProblem = EnvCheckpointInterval + " (how often the wrapper saves the work in " +
				"progress; 0 is never) must be a duration in whole seconds such as 5m, not " + fmt.Sprintf("%q", v)
		}
		c.CheckpointInterval = d
	}
	if c.WrapperCommand == "" {
		c.WrapperCommand = DefaultWrapperCommand
	}
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	if c.BitbucketAPIURL == "" {
		c.BitbucketAPIURL = forge.BitbucketAPIURL
	}
	if c.BitbucketGitURL == "" {
		c.BitbucketGitURL = forge.BitbucketGitURL
	}
	if c.GitHubAPIURL == "" {
		c.GitHubAPIURL = forge.GitHubAPIURL
	}
	if c.GitHubGitURL == "" {
		c.GitHubGitURL = forge.GitHubGitURL
	}
	if c.NotionAPIURL == "" {
		c.NotionAPIURL = NotionAPIURL
	}
	if c.WIPRefs == "" {
		c.WIPRefs = forge.WIPOutsideBranches
	}
	return c, nil
}

func (c Config) Check() error {
	var problems []string
	problems = append(problems, c.storeProblems()...)
	if c.SolidTraceURL == "" {
		problems = append(problems, EnvSolidTraceURL+" (SolidTrace's URL) is not set")
	} else if u, err := url.Parse(c.SolidTraceURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		problems = append(problems, EnvSolidTraceURL+" must be an http:// or https:// URL, not "+fmt.Sprintf("%q", c.SolidTraceURL))
	}
	if c.SolidTraceToken == "" {
		problems = append(problems, EnvSolidTraceToken+" (the Dispatcher's API token) is not set")
	}
	for name, v := range map[string]string{EnvBitbucketAPIURL: c.BitbucketAPIURL, EnvBitbucketGitURL: c.BitbucketGitURL,
		EnvGitHubAPIURL: c.GitHubAPIURL, EnvGitHubGitURL: c.GitHubGitURL, EnvLinearAPIURL: c.LinearAPIURL,
		EnvNotionAPIURL: c.NotionAPIURL, EnvIngestURL: c.SolidTraceIngestURL, EnvWebhookURL: c.WebhookURL} {
		if u, err := url.Parse(v); v != "" && (err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "") {
			problems = append(problems, name+" must be an http:// or https:// URL, not "+fmt.Sprintf("%q", v))
		}
	}
	if c.WIPRefs != "" && c.WIPRefs != forge.WIPOutsideBranches && c.WIPRefs != forge.WIPInBranches {
		problems = append(problems, EnvWIPRefs+" (the place of the work-in-progress refs) must be "+
			forge.WIPOutsideBranches+" or "+forge.WIPInBranches+", not "+fmt.Sprintf("%q", c.WIPRefs))
	}
	if c.AtAccountLimit != "" && c.AtAccountLimit != AtAccountLimitSwitch && c.AtAccountLimit != AtAccountLimitWait {
		problems = append(problems, EnvAtAccountLimit+" (what a Run does at its account's usage limit) must be "+
			AtAccountLimitSwitch+" or "+AtAccountLimitWait+", not "+fmt.Sprintf("%q", c.AtAccountLimit))
	}
	problems = append(problems, c.limitProblems...)
	if c.SenderStartsPerMinute < 0 || c.SenderActiveRuns < 0 {
		problems = append(problems, EnvSenderStartsPerMinute+" and "+EnvSenderActiveRuns+" must be 1 or more")
	}
	if c.scheduleMinIntervalProblem != "" {
		problems = append(problems, c.scheduleMinIntervalProblem)
	}
	if c.returnWaitProblem != "" {
		problems = append(problems, c.returnWaitProblem)
	}
	if c.startWaitProblem != "" {
		problems = append(problems, c.startWaitProblem)
	}
	if c.diskKeepProblem != "" {
		problems = append(problems, c.diskKeepProblem)
	}
	if c.checkpointIntervalProblem != "" {
		problems = append(problems, c.checkpointIntervalProblem)
	}
	if strings.ContainsFunc(c.TriggerWord, unicode.IsSpace) {
		problems = append(problems, EnvTriggerWord+" (the word that starts a comment to a Run) must be one word "+
			"with no spaces, not "+fmt.Sprintf("%q", c.TriggerWord))
	}
	if c.takeOverAttach != "" {
		problems = append(problems, takeOverAttachProblem(c.takeOverAttach, c.VMSSH != ""))
	}
	if problem := vmSSHProblem(c.VMSSH); problem != "" {
		problems = append(problems, problem)
	}
	if c.SquidAllowlist != "" && c.DefaultAllowlist == "" {
		problems = append(problems, EnvDefaultAllowlist+" (the default allowlist, such as the reference "+
			"configuration's squid/allowlist.txt) is not set, and "+EnvSquidAllowlist+" is")
	}
	problems = append(problems, c.nomadProblems()...)
	problems = append(problems, c.environmentProblems()...)
	if len(problems) > 0 {
		return errors.New("the operator configuration is not complete: " + strings.Join(problems, "; ") +
			". Set each in the configuration file or the environment")
	}
	return nil
}

func (c Config) storeProblems() []string {
	var problems []string
	if c.Database == "" {
		problems = append(problems, EnvDatabase+" (the path of the SQLite database) is not set")
	}
	if c.EncryptionKey == "" {
		problems = append(problems, EnvEncryptionKey+" (the key that encrypts the secrets in the database; "+
			"make one with 'openssl rand -base64 32' and keep it) is not set")
	} else if _, err := c.encryptionKey(); err != nil {
		problems = append(problems, err.Error())
	}
	return problems
}

func (c Config) senderLimits() (starts, active int) {
	return cmp.Or(c.SenderStartsPerMinute, DefaultSenderStartsPerMinute),
		cmp.Or(c.SenderActiveRuns, DefaultSenderActiveRuns)
}

func (c Config) ingestURL() string {
	if c.SolidTraceIngestURL != "" {
		return c.SolidTraceIngestURL
	}
	return c.SolidTraceURL
}

func (c Config) nomadProblems() []string {
	if c.machineKindsProblem != "" {
		return []string{c.machineKindsProblem}
	}
	if c.NomadAddress == "" {
		return nil
	}
	var problems []string
	if u, err := url.Parse(c.NomadAddress); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		problems = append(problems, EnvNomadAddress+" must be an http:// or https:// URL, not "+fmt.Sprintf("%q", c.NomadAddress))
	}
	if len(c.MachineKinds) == 0 {
		problems = append(problems, EnvMachineKinds+" (the machine kinds, as name=memory in MB for an agent kind "+
			"or name=memory:environment:max for an environment kind) is not set")
	} else if k, ok := c.MachineKind(""); !ok && c.DefaultMachineKind == "" {
		problems = append(problems, EnvMachineKinds+" has no agent kind (name=memory in MB): task Runs need one")
	} else if !ok {
		problems = append(problems, EnvDefaultMachineKind+" names "+fmt.Sprintf("%q", c.DefaultMachineKind)+
			", which is not in "+EnvMachineKinds)
	} else if k.Purpose != PurposeAgent {
		problems = append(problems, EnvDefaultMachineKind+" names "+fmt.Sprintf("%q", k.Name)+
			", an environment kind: the default kind must be an agent kind")
	}
	if c.WrapperURL == "" {
		problems = append(problems, EnvWrapperURL+" (the private listener's URL as an agent machine reaches it) is not set")
	} else if u, err := url.Parse(c.WrapperURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		problems = append(problems, EnvWrapperURL+" must be an http:// or https:// URL, not "+fmt.Sprintf("%q", c.WrapperURL))
	}
	if !strings.HasPrefix(c.WrapperCommand, "/") {
		problems = append(problems, EnvWrapperCommand+" must be an absolute path, not "+fmt.Sprintf("%q", c.WrapperCommand))
	}
	return problems
}

func readConfigFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read the configuration file: %w", err)
	}
	defer f.Close()
	values := map[string]string{}
	scanner := bufio.NewScanner(f)
	for n := 1; scanner.Scan(); n++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: a line must be NAME=value", path, n)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		values[strings.TrimSpace(name)] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read the configuration file: %w", err)
	}
	return values, nil
}
