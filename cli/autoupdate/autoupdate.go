// Package autoupdate decides when this machine installs the release of
// its SolidTrace instance, and keeps that setting in the config directory.
// The background capture asks it after each upload.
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

// File is the setting and the time of the last try, in the config
// directory.
const File = "auto-update.json"

// lockName is the lock of File.
const lockName = "auto-update.lock"

// Interval is the shortest time between two tries.
const Interval = time.Hour

// State is the content of File. No file is the zero State: off.
type State struct {
	Enabled bool      `json:"enabled"`
	LastTry time.Time `json:"last_try,omitzero"`
}

// Reason is why there is no update.
type Reason string

const (
	Off           Reason = "auto-update is off"
	NotARelease   Reason = "this solidtrace is not a release build"
	ServerUnknown Reason = "the version of the instance is not known"
	ServerNoTag   Reason = "the instance did not send a release tag as its version"
	NotNewer      Reason = "the instance's release is not newer than this solidtrace"
	TriedRecently Reason = "the last try was less than 1 hour ago"
)

// tagPattern is a release tag. Only a tag of this form goes into a
// command line.
var tagPattern = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

// Decide gives the release to install ("" with the reason when there is
// none): the instance's version server, when the setting is on, cli and
// server are release tags, server is newer than cli, and the last try was
// Interval or more before now.
func Decide(s State, cli, server string, now time.Time) (string, Reason) {
	if !s.Enabled {
		return "", Off
	}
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
	if !newer(want, have) {
		return "", NotNewer
	}
	if now.Sub(s.LastTry) < Interval {
		return "", TriedRecently
	}
	return server, ""
}

// IsTag is true when s is a release tag vX.Y.Z.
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

// Read reads File in dir.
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

// Write replaces File in dir with s.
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

// ErrBusy is the answer of Lock when another process holds the lock.
var ErrBusy = errors.New("another solidtrace holds the auto-update lock")

// Lock makes this process the only one that reads and writes File, and
// returns the function that lets it go. It does not wait: it answers
// ErrBusy when another process holds the lock.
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
