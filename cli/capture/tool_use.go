package capture

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// PostToolUse is the hook event after each tool call.
const PostToolUse = "PostToolUse"

// ToolUseEvery is the least time between two captures that PostToolUse
// starts for one Agent session.
const ToolUseEvery = 30 * time.Second

// Due tells whether the hook starts a capture. Only PostToolUse is limited.
// With an error it is true: the limit could not be kept.
//
// One lock for all the Agent sessions stops two calls at the same time from
// starting two captures. The call that starts one also removes the time
// stamps that limit nothing now.
func Due(dir string, in Input, now func() time.Time) (bool, error) {
	if in.HookEventName != PostToolUse || !sessionIDShape.MatchString(in.SessionID) {
		return true, nil
	}
	stamps := filepath.Join(dir, "capture", "tool-use")
	stamp := filepath.Join(stamps, in.SessionID)
	if limits(stamp, now) {
		return false, nil
	}
	unlock, err := (&Capturer{Dir: dir}).lock(context.Background(), "tool-use", true)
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

// limits is true while the time stamp at path is less than ToolUseEvery
// old. A time stamp that is missing, broken or of a later time limits
// nothing.
func limits(path string, now func() time.Time) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, string(data))
	age := now().Sub(at)
	return err == nil && age >= 0 && age < ToolUseEvery
}
