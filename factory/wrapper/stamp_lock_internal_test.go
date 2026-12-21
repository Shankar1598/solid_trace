package wrapper

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// git status writes .git/index when a tracked file's stat data is stale, and
// it holds .git/index.lock while it does. The lead's own git add or git commit
// in the checkout can fail on that lock, so the check's stamp must not write
// the index.
func TestTheStampOfACheckDoesNotWriteTheIndexOfTheWorkTree(t *testing.T) {
	t.Setenv("GIT_OPTIONAL_LOCKS", "")
	os.Unsetenv("GIT_OPTIONAL_LOCKS")
	e, _ := executionWithScript(t, &startingBoundary{fakeBoundary{emptyAfter: 1}}, func(string, []byte) (int, any) {
		return http.StatusOK, struct{}{}
	})
	e.workDir, _ = gitWorkDir(t)
	tracked := filepath.Join(e.workDir, "tracked.txt")
	if err := os.WriteFile(tracked, []byte("content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, "-C", e.workDir, "add", "tracked.txt")
	gitRun(t, "-C", e.workDir, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "Track")
	// A new mtime and the same content: git status must refresh the index to learn that.
	later := time.Now().Add(-time.Hour)
	if err := os.Chtimes(tracked, later, later); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(e.workDir, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	post := onSocket(t, e)

	status, answer := post("/check", `{"command":"true"}`)

	got := checkOf(t, "/check", status, answer)
	if !got.Passed || !got.Clean {
		t.Fatalf("the check passed %v, clean %v, want both true", got.Passed, got.Clean)
	}
	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("the stamp of the check rewrote .git/index (it took index.lock); want the index unchanged")
	}
}
