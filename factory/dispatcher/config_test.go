package dispatcher_test

import (
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/forge"
)

func TestTheOperatorSetsTheShortestIntervalOfASchedule(t *testing.T) {
	valid := map[string]string{
		dispatcher.EnvSolidTraceURL:   "https://console.example.com",
		dispatcher.EnvSolidTraceToken: "stk_x",
		dispatcher.EnvDatabase:        "/var/lib/dispatcher/d.sqlite3",
		dispatcher.EnvEncryptionKey:   "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
	}
	load := func(value string) (dispatcher.Config, error) {
		env := map[string]string{dispatcher.EnvScheduleMinInterval: value}
		for k, v := range valid {
			env[k] = v
		}
		return dispatcher.LoadConfig("", func(k string) string { return env[k] })
	}
	if c, err := load("15m"); err != nil || c.ScheduleMinInterval != 15*time.Minute {
		t.Errorf("15m: %v, %v", c.ScheduleMinInterval, err)
	}
	for _, wrong := range []string{"an hour", "-1h", "0"} {
		if _, err := load(wrong); err == nil || !strings.Contains(err.Error(), dispatcher.EnvScheduleMinInterval) {
			t.Errorf("%q: the error %v does not name %s", wrong, err, dispatcher.EnvScheduleMinInterval)
		}
	}
}

// The operator sets how long a dev environment waits for its lost VM to
// come back. A value that is not a positive duration is a Check error.
func TestTheOperatorSetsTheReturnWaitOfADevEnvironment(t *testing.T) {
	valid := map[string]string{
		dispatcher.EnvSolidTraceURL:   "https://console.example.com",
		dispatcher.EnvSolidTraceToken: "stk_x",
		dispatcher.EnvDatabase:        "/var/lib/dispatcher/d.sqlite3",
		dispatcher.EnvEncryptionKey:   "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
	}
	load := func(value string) (dispatcher.Config, error) {
		env := map[string]string{dispatcher.EnvEnvironmentReturnWait: value}
		for k, v := range valid {
			env[k] = v
		}
		return dispatcher.LoadConfig("", func(k string) string { return env[k] })
	}
	if c, err := load("20m"); err != nil || c.EnvironmentReturnWait != 20*time.Minute {
		t.Errorf("20m: %v, %v", c.EnvironmentReturnWait, err)
	}
	if c, err := load(""); err != nil || c.EnvironmentReturnWait != 0 {
		t.Errorf("no value: %v, %v, want 0 (the default wait)", c.EnvironmentReturnWait, err)
	}
	for _, wrong := range []string{"a while", "-15m", "0"} {
		if _, err := load(wrong); err == nil || !strings.Contains(err.Error(), dispatcher.EnvEnvironmentReturnWait) {
			t.Errorf("%q: the error %v does not name %s", wrong, err, dispatcher.EnvEnvironmentReturnWait)
		}
	}
}

// The operator sets how long a dev environment waits for its first VM to
// join. A value that is not a positive duration is a Check error.
func TestTheOperatorSetsTheStartWaitOfADevEnvironment(t *testing.T) {
	valid := map[string]string{
		dispatcher.EnvSolidTraceURL:   "https://console.example.com",
		dispatcher.EnvSolidTraceToken: "stk_x",
		dispatcher.EnvDatabase:        "/var/lib/dispatcher/d.sqlite3",
		dispatcher.EnvEncryptionKey:   "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
	}
	load := func(value string) (dispatcher.Config, error) {
		env := map[string]string{dispatcher.EnvEnvironmentStartWait: value}
		for k, v := range valid {
			env[k] = v
		}
		return dispatcher.LoadConfig("", func(k string) string { return env[k] })
	}
	if c, err := load("45m"); err != nil || c.EnvironmentStartWait != 45*time.Minute {
		t.Errorf("45m: %v, %v", c.EnvironmentStartWait, err)
	}
	if c, err := load(""); err != nil || c.EnvironmentStartWait != 0 {
		t.Errorf("no value: %v, %v, want 0 (the default wait)", c.EnvironmentStartWait, err)
	}
	for _, wrong := range []string{"a while", "-30m", "0"} {
		if _, err := load(wrong); err == nil || !strings.Contains(err.Error(), dispatcher.EnvEnvironmentStartWait) {
			t.Errorf("%q: the error %v does not name %s", wrong, err, dispatcher.EnvEnvironmentStartWait)
		}
	}
}

// The operator sets how long the Dispatcher keeps the disk of a dev environment's VM.
// A value that is not a positive duration is a Check error.
func TestTheOperatorSetsTheKeepTimeOfADevVMsDisk(t *testing.T) {
	valid := map[string]string{
		dispatcher.EnvSolidTraceURL:   "https://console.example.com",
		dispatcher.EnvSolidTraceToken: "stk_x",
		dispatcher.EnvDatabase:        "/var/lib/dispatcher/d.sqlite3",
		dispatcher.EnvEncryptionKey:   "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
	}
	load := func(value string) (dispatcher.Config, error) {
		env := map[string]string{dispatcher.EnvEnvironmentDiskKeep: value}
		for k, v := range valid {
			env[k] = v
		}
		return dispatcher.LoadConfig("", func(k string) string { return env[k] })
	}
	if c, err := load("72h"); err != nil || c.EnvironmentDiskKeep != 72*time.Hour {
		t.Errorf("72h: %v, %v", c.EnvironmentDiskKeep, err)
	}
	if c, err := load(""); err != nil || c.EnvironmentDiskKeep != 0 {
		t.Errorf("no value: %v, %v, want 0 (the default, 7 days)", c.EnvironmentDiskKeep, err)
	}
	if dispatcher.DefaultEnvironmentDiskKeep != 7*24*time.Hour {
		t.Errorf("the default keep time is %v, want 7 days", dispatcher.DefaultEnvironmentDiskKeep)
	}
	for _, wrong := range []string{"7d", "-1h", "0"} {
		if _, err := load(wrong); err == nil || !strings.Contains(err.Error(), dispatcher.EnvEnvironmentDiskKeep) {
			t.Errorf("%q: the error %v does not name %s", wrong, err, dispatcher.EnvEnvironmentDiskKeep)
		}
	}
}

// Each case has one wrong value; the error names it, and only it.
func TestTheConfigurationNamesTheOneWrongForgeSetting(t *testing.T) {
	valid := map[string]string{
		dispatcher.EnvSolidTraceURL:   "https://console.example.com",
		dispatcher.EnvSolidTraceToken: "stk_x",
		dispatcher.EnvDatabase:        "/var/lib/dispatcher/d.sqlite3",
		dispatcher.EnvEncryptionKey:   "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
	}
	cases := []struct{ name, value string }{
		{dispatcher.EnvWIPRefs, "refs/tags/wip"},
		{dispatcher.EnvBitbucketAPIURL, "api.bitbucket.example"},
		{dispatcher.EnvBitbucketGitURL, "ftp://bitbucket.example"},
		{dispatcher.EnvNotionAPIURL, "api.notion.example"},
		{dispatcher.EnvIngestURL, "ingest.example.com:4443"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := map[string]string{c.name: c.value}
			for k, v := range valid {
				env[k] = v
			}
			_, err := dispatcher.LoadConfig("", func(k string) string { return env[k] })
			if err == nil || !strings.Contains(err.Error(), c.name) {
				t.Fatalf("the error %v does not name %s", err, c.name)
			}
			for _, other := range cases {
				if other.name != c.name && strings.Contains(err.Error(), other.name) {
					t.Errorf("the error %q names %s, which is valid", err, other.name)
				}
			}
		})
	}
	for _, place := range []string{forge.WIPOutsideBranches, forge.WIPInBranches, ""} {
		env := map[string]string{dispatcher.EnvWIPRefs: place}
		for k, v := range valid {
			env[k] = v
		}
		if _, err := dispatcher.LoadConfig("", func(k string) string { return env[k] }); err != nil {
			t.Errorf("the place %q: %v", place, err)
		}
	}
	// With no value, the Dispatcher calls Notion's own API.
	if c, err := dispatcher.LoadConfig("", func(k string) string { return valid[k] }); err != nil ||
		c.NotionAPIURL != dispatcher.NotionAPIURL {
		t.Errorf("the default Notion API is %q (%v), want %s", c.NotionAPIURL, err, dispatcher.NotionAPIURL)
	}
}

func TestTheAccountLimitSettingIsSwitchOrWait(t *testing.T) {
	valid := map[string]string{
		dispatcher.EnvSolidTraceURL:   "https://console.example.com",
		dispatcher.EnvSolidTraceToken: "stk_x",
		dispatcher.EnvDatabase:        "/var/lib/dispatcher/d.sqlite3",
		dispatcher.EnvEncryptionKey:   "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
	}
	load := func(value string) error {
		env := map[string]string{dispatcher.EnvAtAccountLimit: value}
		for k, v := range valid {
			env[k] = v
		}
		_, err := dispatcher.LoadConfig("", func(k string) string { return env[k] })
		return err
	}
	for _, good := range []string{"", dispatcher.AtAccountLimitSwitch, dispatcher.AtAccountLimitWait} {
		if err := load(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	for _, wrong := range []string{"stay", "Wait", "off"} {
		if err := load(wrong); err == nil || !strings.Contains(err.Error(), dispatcher.EnvAtAccountLimit) {
			t.Errorf("%q: the error %v does not name %s", wrong, err, dispatcher.EnvAtAccountLimit)
		}
	}
}

func TestTheSquidAllowlistNeedsTheDefaultList(t *testing.T) {
	env := map[string]string{
		dispatcher.EnvSolidTraceURL:   "https://console.example.com",
		dispatcher.EnvSolidTraceToken: "stk_x",
		dispatcher.EnvDatabase:        "/var/lib/dispatcher/d.sqlite3",
		dispatcher.EnvEncryptionKey:   "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
		dispatcher.EnvSquidAllowlist:  "/etc/squid/allowlist.txt",
	}
	getenv := func(k string) string { return env[k] }
	if _, err := dispatcher.LoadConfig("", getenv); err == nil || !strings.Contains(err.Error(), dispatcher.EnvDefaultAllowlist) {
		t.Errorf("with no default list: %v", err)
	}
	env[dispatcher.EnvDefaultAllowlist] = "/etc/factory/allowlist.txt"
	env[dispatcher.EnvSquidReload] = "systemctl reload squid"
	c, err := dispatcher.LoadConfig("", getenv)
	if err != nil || c.SquidAllowlist != "/etc/squid/allowlist.txt" || c.DefaultAllowlist != "/etc/factory/allowlist.txt" ||
		c.SquidReload != "systemctl reload squid" {
		t.Errorf("%+v %v", c, err)
	}
}
