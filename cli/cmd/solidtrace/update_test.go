package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCurl puts a curl on PATH that runs body (with the URL in "$2") in
// place of the download.
func fakeCurl(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "curl"), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestUpdateRunsTheSetupScriptOfTheTagInTheFolderOfThisBinary(t *testing.T) {
	// The fake download is a script that prints what it got.
	fakeCurl(t, `printf 'echo "url=%s version=$SOLIDTRACE_VERSION dir=$SOLIDTRACE_INSTALL_DIR"\n' "$2"`)
	var log bytes.Buffer
	if err := update(context.Background(), "v0.28.0", &log); err != nil {
		t.Fatalf("update: %v\n%s", err, log.String())
	}
	self, _ := os.Executable()
	want := "url=https://raw.githubusercontent.com/Shankar1598/solid_trace/v0.28.0/cli/setup-claude-code.sh version=v0.28.0 dir=" + filepath.Dir(self)
	if got := strings.TrimSpace(log.String()); got != want {
		t.Errorf("the setup script got\n%s\nwant\n%s", got, want)
	}
}

func TestUpdateFailsWhenTheDownloadFails(t *testing.T) {
	fakeCurl(t, `echo "curl: (22) The requested URL returned error: 404" >&2; exit 22`)
	var log bytes.Buffer
	if err := update(context.Background(), "v0.28.0", &log); err == nil {
		t.Fatalf("no error\n%s", log.String())
	}
	if !strings.Contains(log.String(), "404") {
		t.Errorf("the log does not have curl's error: %q", log.String())
	}
}

func TestUpdateRunsNothingForATextThatIsNotATag(t *testing.T) {
	fakeCurl(t, `echo ran`)
	var log bytes.Buffer
	if err := update(context.Background(), "v0.28.0;id", &log); err == nil {
		t.Fatal("no error")
	}
	if log.Len() != 0 {
		t.Errorf("a command ran: %q", log.String())
	}
}
