package capture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// PostToolUse is the hook event after a tool call that succeeds. A call that
// fails has another event, which the plugin does not use.
const PostToolUse = "PostToolUse"

// toolUse is true for the input of PostToolUse.
func (in Input) toolUse() bool { return in.HookEventName == PostToolUse }

// toolUseEvery is the least time between two captures that PostToolUse
// starts for one Agent session.
const toolUseEvery = 30 * time.Second

// ClaimStart tells whether the hook starts a capture now, and writes the time
// stamp of that start. Only PostToolUse is limited and has a time stamp. With
// an error it is true: the limit could not be kept.
//
// One lock for all the Agent sessions stops two calls at the same time from
// starting two captures. A call does not wait for it: when another call holds
// it, also a call of another Agent session, this one starts no capture, and
// the next tool call tries again. The call that starts a capture also removes
// the time stamps that limit nothing now.
func ClaimStart(dir string, in Input, now func() time.Time) (bool, error) {
	if !in.toolUse() || !sessionIDShape.MatchString(in.SessionID) {
		return true, nil
	}
	stamps := filepath.Join(dir, "capture", "tool-use")
	stamp := filepath.Join(stamps, in.SessionID)
	if limits(stamp, now) {
		return false, nil
	}
	unlock, err := (&Capturer{Dir: dir}).lock(context.Background(), "tool-use", false)
	if errors.Is(err, errBusy) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	defer unlock()
	if limits(stamp, now) {
		return false, nil
	}
	old, _ := os.ReadDir(stamps)
	for _, e := range old {
		if path := filepath.Join(stamps, e.Name()); !limits(path, now) {
			_ = os.Remove(path)
		}
	}
	return true, writeFile(stamp, []byte(now().Format(time.RFC3339Nano)))
}

// limits is true while the time stamp at path is less than toolUseEvery
// old. A time stamp that is missing, broken or of a later time limits
// nothing.
func limits(path string, now func() time.Time) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, string(data))
	age := now().Sub(at)
	return err == nil && age >= 0 && age < toolUseEvery
}
