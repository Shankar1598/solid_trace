package capture

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// RunUpload is one upload of a Run's Agent session, by the wrapper of its
// Execution.
type RunUpload struct {
	SessionID string
	// ProjectDir is the Claude project directory: it holds <id>.jsonl and
	// the <id>/ directory.
	ProjectDir string
	// Dir is ProjectDir, opened by the caller before the agent's first
	// process starts (nil: UploadRun opens ProjectDir). Each read goes
	// through it, so a link that the agent puts in place of ProjectDir, or
	// of a parent of it, does not move the upload to another directory.
	Dir *os.Root
	// Repository is the Run's repository, from its Factory settings.
	Repository Repository
	// RunID and Project name the Run and its Project (slug).
	RunID, Project string
	// Extra are directories under ProjectDir whose files go with this
	// Agent session, such as the Run's artifacts/.
	Extra []string
	// Final sends each file that is not .jsonl at once, as at SessionEnd.
	Final bool
}

// UploadRun sends the new bytes of a Run's Agent session with capture's
// rules: whole lines of each .jsonl file from the server's end offset, and
// each other file whole, when it did not change since the last upload or
// the upload is Final. It has no captured repositories check: a Run's
// repository comes from its Factory settings, and its token reaches only
// the Run's Agent sessions. Files open inside Dir only.
func (c *Capturer) UploadRun(ctx context.Context, r RunUpload) error {
	if !sessionIDShape.MatchString(r.SessionID) {
		return fmt.Errorf("%q is not an Agent session id", r.SessionID)
	}
	in := Input{SessionID: r.SessionID, TranscriptPath: filepath.Join(r.ProjectDir, r.SessionID+".jsonl")}
	if r.Final {
		in.HookEventName = SessionEnd
	}
	unlock, err := c.lock(ctx, r.SessionID, true)
	if err != nil {
		return err
	}
	defer unlock()
	dir := r.Dir
	if dir == nil {
		if dir, err = os.OpenRoot(r.ProjectDir); err != nil {
			return err
		}
		defer dir.Close()
	}
	u := &upload{c: c, in: in, repo: r.Repository, root: r.ProjectDir, dir: dir, forRun: &r}
	return u.run(ctx)
}
