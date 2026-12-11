package fakedocker

import (
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const EnvDir = "FAKE_DOCKER_DIR"

type Docker struct{ dir string }

func New(dir string) (*Docker, error) {
	for _, d := range []string{"running", "killed", "stopped"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return nil, err
		}
	}
	return &Docker{dir: dir}, nil
}

func (d *Docker) Dir() string { return d.dir }

func (d *Docker) Running() []string { return list(filepath.Join(d.dir, "running")) }

func (d *Docker) Killed() []string { return list(filepath.Join(d.dir, "killed")) }

// Stopped gives each container that docker stop stopped, with the time
// that the stop gave it before SIGKILL (its --time).
func (d *Docker) Stopped() map[string]string {
	stopped := map[string]string{}
	for _, id := range list(filepath.Join(d.dir, "stopped")) {
		b, _ := os.ReadFile(filepath.Join(d.dir, "stopped", id))
		stopped[id] = string(b)
	}
	return stopped
}

func (d *Docker) Hang(on bool) error {
	path := filepath.Join(d.dir, "hang")
	if on {
		return os.WriteFile(path, nil, 0o644)
	}
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func list(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var ids []string
	for _, e := range entries {
		ids = append(ids, e.Name())
	}
	sort.Strings(ids)
	return ids
}

func Main(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	dir := getenv(EnvDir)
	if dir == "" {
		fmt.Fprintln(stderr, "fake docker: "+EnvDir+" is not set")
		return 1
	}
	if _, err := os.Stat(filepath.Join(dir, "hang")); err == nil {
		time.Sleep(60 * time.Second)
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, "fake docker: no command")
		return 1
	}
	switch args[0] {
	case "run":
		var b [6]byte
		rand.Read(b[:])
		id := fmt.Sprintf("%x", b)
		if err := os.WriteFile(filepath.Join(dir, "running", id), nil, 0o644); err != nil {
			fmt.Fprintln(stderr, "fake docker:", err)
			return 1
		}
		fmt.Fprintln(stdout, id)
	case "ps":
		for _, id := range list(filepath.Join(dir, "running")) {
			fmt.Fprintln(stdout, id)
		}
	case "kill", "stop":
		to, ids, grace := "killed", args[1:], ""
		if args[0] == "stop" {
			to, grace = "stopped", "10"
			if len(ids) > 1 && (ids[0] == "--time" || ids[0] == "-t") {
				grace, ids = ids[1], ids[2:]
			}
		}
		code := 0
		for _, id := range ids {
			if err := os.Rename(filepath.Join(dir, "running", id), filepath.Join(dir, to, id)); err != nil {
				fmt.Fprintf(stderr, "Error response from daemon: No such container: %s\n", id)
				code = 1
				continue
			}
			if err := os.WriteFile(filepath.Join(dir, to, id), []byte(grace), 0o644); err != nil {
				fmt.Fprintln(stderr, "fake docker:", err)
				code = 1
				continue
			}
			fmt.Fprintln(stdout, id)
		}
		return code
	default:
		fmt.Fprintf(stderr, "fake docker: no command %q\n", args[0])
		return 1
	}
	return 0
}
