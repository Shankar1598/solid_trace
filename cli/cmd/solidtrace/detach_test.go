package main

import (
	"bytes"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/solidtrace/cli/credentials"
)

func TestMain(m *testing.M) {
	if os.Getenv("SOLIDTRACE_TEST_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestTheHookReturnsAtOnceWhenTheServerDoesNotAnswer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	connected := make(chan net.Conn, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			connected <- c
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		for {
			select {
			case c := <-connected:
				c.Close()
			default:
				return
			}
		}
	})

	config := t.TempDir()
	url := "http://" + ln.Addr().String()
	err = credentials.Store{Dir: config}.Save(credentials.Credentials{
		InstanceURL: url, IngestURL: url, TokenEndpoint: url + "/oauth/token", ClientID: "solidtrace-cli",
		Resource: url + "/factory", AccessToken: "live", AccessTokenExpiresAt: time.Now().Add(time.Hour),
		RefreshToken: "r", Organization: &credentials.Organization{Name: "Acme", Slug: "acme"},
	})
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(t.TempDir(), "projects", "-repo")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(project, "6f1c2a7e-3b4d-4e5f-8a9b-0c1d2e3f4a5b.jsonl")
	if err := os.WriteFile(transcript, []byte("{\"cwd\":\"/repo\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "capture", "--detach")
	cmd.Env = append(os.Environ(), "SOLIDTRACE_TEST_MAIN=1", "SOLIDTRACE_CONFIG_DIR="+config)
	cmd.Stdin = strings.NewReader(`{"session_id":"6f1c2a7e-3b4d-4e5f-8a9b-0c1d2e3f4a5b","transcript_path":"` +
		transcript + `","cwd":"/repo","hook_event_name":"Stop"}`)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(stdout)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("hook: %v\n%s", err, stderr.String())
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("the hook took %v; it must return at once", took)
	}
	if len(out) != 0 || stderr.Len() != 0 {
		t.Fatalf("the hook wrote %q and %q", out, stderr.String())
	}

	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
		t.Fatal(err)
	}

	var c net.Conn
	select {
	case c = <-connected:
	case <-time.After(10 * time.Second):
		log, _ := os.ReadFile(filepath.Join(config, "capture.log"))
		t.Fatalf("the background capture did not reach the server\ncapture.log: %s", log)
	}
	connected <- c
	if err := c.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4096)
	for {
		if _, err := c.Read(buf); err != nil {
			if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
				t.Fatalf("the background capture ended with the hook's process group: %v", err)
			}
			break
		}
	}
}
