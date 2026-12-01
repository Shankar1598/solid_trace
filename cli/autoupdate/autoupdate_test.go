package autoupdate_test

import (
	"errors"
	"testing"
	"time"

	"github.com/solidtrace/cli/autoupdate"
)

func TestDecide(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	on := autoupdate.State{Enabled: true}
	cases := []struct {
		name        string
		state       autoupdate.State
		cli, server string
		tag         string
		reason      autoupdate.Reason
	}{
		{"newer patch", on, "v0.27.0", "v0.27.1", "v0.27.1", ""},
		{"newer minor", on, "v0.27.9", "v0.28.0", "v0.28.0", ""},
		{"newer major", on, "v0.99.0", "v1.0.0", "v1.0.0", ""},
		{"numbers, not text", on, "v0.9.0", "v0.10.0", "v0.10.0", ""},
		{"off", autoupdate.State{}, "v0.27.0", "v0.28.0", "", autoupdate.Off},
		{"dev build", on, "dev", "v0.28.0", "", autoupdate.NotARelease},
		{"dev server", on, "v0.27.0", "dev", "", autoupdate.ServerNoTag},
		{"no header", on, "v0.27.0", "", "", autoupdate.ServerUnknown},
		{"no v", on, "v0.27.0", "0.28.0", "", autoupdate.ServerNoTag},
		{"pre-release", on, "v0.27.0", "v0.28.0-rc1", "", autoupdate.ServerNoTag},
		{"shell text", on, "v0.27.0", "v0.28.0;rm -rf ~", "", autoupdate.ServerNoTag},
		{"new line", on, "v0.27.0", "v0.28.0\n", "", autoupdate.ServerNoTag},
		{"leading zero", on, "v0.27.0", "v0.028.0", "", autoupdate.ServerNoTag},
		{"same", on, "v0.27.0", "v0.27.0", "", autoupdate.NotNewer},
		{"older", on, "v0.28.0", "v0.27.5", "", autoupdate.NotNewer},
		{"tried 59 minutes ago", autoupdate.State{Enabled: true, LastTry: now.Add(-59 * time.Minute)}, "v0.27.0", "v0.28.0", "", autoupdate.TriedRecently},
		{"tried 1 hour ago", autoupdate.State{Enabled: true, LastTry: now.Add(-time.Hour)}, "v0.27.0", "v0.28.0", "v0.28.0", ""},
		{"last try in the future", autoupdate.State{Enabled: true, LastTry: now.Add(time.Minute)}, "v0.27.0", "v0.28.0", "", autoupdate.TriedRecently},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tag, reason := autoupdate.Decide(c.state, c.cli, c.server, now)
			if tag != c.tag || reason != c.reason {
				t.Errorf("Decide(%+v, %q, %q) = %q, %q; want %q, %q", c.state, c.cli, c.server, tag, reason, c.tag, c.reason)
			}
		})
	}
}

func TestReadWithNoFileIsOff(t *testing.T) {
	s, err := autoupdate.Read(t.TempDir())
	if err != nil || s != (autoupdate.State{}) {
		t.Fatalf("Read: %+v, %v", s, err)
	}
}

func TestWriteThenRead(t *testing.T) {
	dir := t.TempDir()
	want := autoupdate.State{Enabled: true, LastTry: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	if err := autoupdate.Write(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := autoupdate.Read(dir)
	if err != nil || !got.LastTry.Equal(want.LastTry) || got.Enabled != want.Enabled {
		t.Fatalf("Read: %+v, %v; want %+v", got, err, want)
	}
}

func TestASecondLockIsBusy(t *testing.T) {
	dir := t.TempDir()
	unlock, err := autoupdate.Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := autoupdate.Lock(dir); !errors.Is(err, autoupdate.ErrBusy) {
		t.Fatalf("second Lock: %v, want ErrBusy", err)
	}
	unlock()
	again, err := autoupdate.Lock(dir)
	if err != nil {
		t.Fatalf("Lock after unlock: %v", err)
	}
	again()
}
