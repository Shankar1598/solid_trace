package wrapper

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// The kept disk of an earlier dev VM. The delete of a dev VM keeps its
// disk for some days, and the Dispatcher gives the next dev VM of the same
// person and branch the newest such disk, read only (Task.PreviousDisk).
// The wrapper mounts it at ~/previous, as root, read only: the run user
// reads the files of that VM there, such as the files that git ignores and
// the home. The first shell says whose files they are.

// mountPreviousDisk mounts the dev environment's kept disk at
// ~/previous, and adds the line about it to the first shell's note, and
// the Dispatcher's line about a disk that the VM does not mount.
func (e *execution) mountPreviousDisk() {
	p := e.task.PreviousDisk
	if p == nil {
		return
	}
	if p.Skipped != "" {
		defer e.addShellNote(p.Skipped + ".")
	}
	if p.Disk == "" {
		return
	}
	until := p.KeptUntil.UTC().Format("2006-01-02 15:04 MST")
	line := fmt.Sprintf("the files of %s's VM (kept until %s) are at ~/previous, read only.", p.Run, until)
	if p.NotMounted != "" {
		line = fmt.Sprintf("the files of %s's VM stayed on its disk %s until %s: they are not mounted, because %s.",
			p.Run, p.Disk, until, p.NotMounted)
	} else if err := mountReadOnly(e.cfg.mount, e.cfg.previousDisk, e.cfg.previousDir()); err != nil {
		fmt.Fprintln(e.log, "wrapper: mount the kept disk:", err)
		line = fmt.Sprintf("the files of %s's VM are on its disk %s until %s, but their mount at ~/previous "+
			"failed: %v.", p.Run, p.Disk, until, err)
	}
	e.addShellNote(line)
}

// mountReadOnly mounts source at target, read only, with the mount
// program: a block device with no journal replay (the disk is read only),
// a folder as a bind of it and of the mounts in it. A target that is a
// mount point already (an earlier Execution on this VM mounted it) stays.
func mountReadOnly(program, source, target string) error {
	if mountPoint(target) {
		return nil
	}
	info, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("the VM has no disk at %s: %w", source, err)
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	args := []string{"-o", "ro,noload", source, target}
	if info.IsDir() {
		args = []string{"--rbind", "-o", "ro", source, target}
	}
	if out, err := exec.Command(program, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s %s: %v: %s", program, strings.Join(args, " "), err, lastLines(string(out), 3))
	}
	return nil
}

// mountPoint tells if path is a mount point of this mount namespace.
func mountPoint(path string) bool {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if fields := strings.Fields(line); len(fields) > 4 && fields[4] == path {
			return true
		}
	}
	return false
}
