package autoupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"time"
)

const File = "auto-update.json"

const lockName = "auto-update.lock"

const Interval = time.Hour

type State struct {
	Enabled bool      `json:"enabled"`
	LastTry time.Time `json:"last_try,omitzero"`
}

type Reason string

const (
	Off           Reason = "auto-update is off"
	NotARelease   Reason = "this solidtrace is not a release build"
	ServerUnknown Reason = "the version of the instance is not known"
	ServerNoTag   Reason = "the instance did not send a release tag as its version"
	NotNewer      Reason = "the instance's release is not newer than this solidtrace"
	Older         Reason = "the instance's release is older than this solidtrace"
	TriedRecently Reason = "the last try was less than 1 hour ago"
)

var tagPattern = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

func Decide(s State, cli, server string, now time.Time) (string, Reason) {
	if !s.Enabled {
		return "", Off
	}
	tag, reason := Target(cli, server)
	if reason == Older || (reason == "" && tag == cli) {
		return "", NotNewer
	}
	if reason != "" {
		return "", reason
	}
	if now.Sub(s.LastTry) < Interval {
		return "", TriedRecently
	}
	return tag, ""
}

// Target gives the instance's release when this solidtrace may install it:
// both are releases, and the instance's is not older.
func Target(cli, server string) (string, Reason) {
	have, ok := parse(cli)
	if !ok {
		return "", NotARelease
	}
	if server == "" {
		return "", ServerUnknown
	}
	want, ok := parse(server)
	if !ok {
		return "", ServerNoTag
	}
	if newer(have, want) {
		return "", Older
	}
	return server, ""
}

func IsTag(s string) bool { return tagPattern.MatchString(s) }

func parse(tag string) ([3]int, bool) {
	m := tagPattern.FindStringSubmatch(tag)
	if m == nil {
		return [3]int{}, false
	}
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

func newer(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func Read(dir string) (State, error) {
	var s State
	data, err := os.ReadFile(filepath.Join(dir, File))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("%s: %w", filepath.Join(dir, File), err)
	}
	return s, nil
}

func Write(dir string, s State) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".auto-update-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, File))
}

var ErrBusy = errors.New("another solidtrace holds the auto-update lock")

func Lock(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("lock %s: %w", f.Name(), err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
