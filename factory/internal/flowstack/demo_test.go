package main

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDemoDownSaysThatTheRunsGoAndTheAgentSessionsStay(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "mise"), []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	f := demoFlags{consoleDir: t.TempDir()}
	if err := writeState(f, &demoState{Org: "acme", Project: "shop"}); err != nil {
		t.Fatal(err)
	}

	code, out := printed(t, func() int { return demoDown(f) })
	if code != 0 {
		t.Fatalf("demo down ended with %d: %s", code, out)
	}
	if !regexp.MustCompile(`Runs (go|are gone)\b`).MatchString(out) || !strings.Contains(out, "Agent sessions stay in SolidTrace") {
		t.Errorf("demo down does not say that the Runs go and the Agent sessions stay: %s", out)
	}
	if strings.Contains(out, "Runs and") {
		t.Errorf("demo down says that the Runs stay: %s", out)
	}
}

func printed(t *testing.T, do func() int) (int, string) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = write
	code := do()
	os.Stdout = stdout
	write.Close()
	out, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}
	return code, string(out)
}
