package wrapper

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// The kept disk of an earlier VM of a dev environment. The delete of the
// VM of a dev environment keeps its disk for some days, and the Dispatcher
// gives the next VM of the same person and branch the newest such disk,
// read only (Task.PreviousDisk). The wrapper mounts it at ~/previous, as
// root, read only: the run user reads the files of that VM there, such as
// the files that git ignores and the home. The first shell says whose
// files they are.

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
	} else if err := mountReadOnly(e.cfg.mount, e.runUser, e.cfg.previousDisk, e.cfg.previousDir()); err != nil {
		fmt.Fprintln(e.log, "wrapper: mount the kept disk:", err)
		line = fmt.Sprintf("the files of %s's VM are on its disk %s until %s, but their mount at ~/previous "+
			"failed: %v.", p.Run, p.Disk, until, err)
	}
	e.addShellNote(line)
}

// The mount options of the kept disk: read only, with no set-user-ID
// programs, no device files and no programs that run from it. A disk that
// the VM has read only cannot replay its journal: ext4 mounts it with
// noload, and xfs with norecovery. The kept disk is a clone of the same
// image as the VM's boot disk, with the same file system UUID: xfs
// refuses a second mount of a UUID without nouuid. ext4 does not examine
// the UUID at a mount by device.
const (
	ext4Options = "ro,noload,nosuid,nodev,noexec"
	xfsOptions  = "ro,norecovery,nouuid,nosuid,nodev,noexec"
	bindOptions = "ro,nosuid,nodev,noexec"
)

// previousDiskWait is the longest time that the wrapper waits for the kept
// disk at its source. The create command attaches the kept disk after the
// VM runs, so that the boot does not see it: the VM's Nomad client can
// start the Execution before the attach ends.
var previousDiskWait = 3 * time.Minute

// mountReadOnly mounts source at target, read only, with the mount
// program: a block device as ext4, else as xfs, and a folder as a bind of
// it and of the mounts in it. A target that is a mount point already (an
// earlier Execution on this VM mounted it) stays. It waits for the source
// for at most previousDiskWait. Root makes the target as the run user r's
// folder, and follows no link: a link or a file that is not a folder at
// the target stops the mount.
func mountReadOnly(program string, r runUser, source, target string) error {
	if mountPoint(target) {
		return nil
	}
	info, err := os.Stat(source)
	for deadline := time.Now().Add(previousDiskWait); err != nil && time.Now().Before(deadline); {
		time.Sleep(time.Second)
		info, err = os.Stat(source)
	}
	if err != nil {
		return fmt.Errorf("the VM has no disk at %s after %s: %w", source, previousDiskWait, err)
	}
	if err := r.mkdirAll(target); err != nil {
		return err
	}
	attempts := [][]string{{"-o", ext4Options, source, target}, {"-t", "xfs", "-o", xfsOptions, source, target}}
	if info.IsDir() {
		attempts = [][]string{{"--rbind", "-o", bindOptions, source, target}}
	}
	var failures []string
	for _, args := range attempts {
		out, err := exec.Command(program, args...).CombinedOutput()
		if err == nil {
			return nil
		}
		failures = append(failures, fmt.Sprintf("%s %s: %v: %s", program, strings.Join(args, " "), err,
			strings.Join(strings.Fields(lastLines(string(out), 3)), " ")))
	}
	return errors.New(strings.Join(failures, "; "))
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
