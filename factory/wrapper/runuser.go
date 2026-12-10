package wrapper

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
)

const EnvRunUser = "WRAPPER_RUN_USER"

const defaultRunUser = "agent"

type runUser struct {
	name       string
	uid, gid   int
	home       string
	credential *syscall.Credential
}

func lookupRunUser(name string) (runUser, error) {
	if name == "" {
		name = defaultRunUser
	}
	u, err := user.Lookup(name)
	if err != nil {
		return runUser{}, fmt.Errorf("the run user %s is not on this machine (%s): %v", name, EnvRunUser, err)
	}
	r := runUser{name: name, home: u.HomeDir}
	if r.uid, err = strconv.Atoi(u.Uid); err != nil {
		return runUser{}, fmt.Errorf("the run user %s has the user id %q: %v", name, u.Uid, err)
	}
	if r.gid, err = strconv.Atoi(u.Gid); err != nil {
		return runUser{}, fmt.Errorf("the run user %s has the group id %q: %v", name, u.Gid, err)
	}
	self := os.Geteuid()
	switch {
	case self == 0 && r.uid == 0:
		return runUser{}, fmt.Errorf("the run user %s is root: the harness never runs as root (%s)", name, EnvRunUser)
	case self == 0:
		ids, err := u.GroupIds()
		if err != nil {
			return runUser{}, fmt.Errorf("the groups of the run user %s: %v", name, err)
		}
		var groups []uint32
		for _, id := range ids {
			g, err := strconv.ParseUint(id, 10, 32)
			if err != nil {
				return runUser{}, fmt.Errorf("the run user %s has the group id %q: %v", name, id, err)
			}
			groups = append(groups, uint32(g))
		}
		r.credential = &syscall.Credential{Uid: uint32(r.uid), Gid: uint32(r.gid), Groups: groups}
	case self != r.uid:
		return runUser{}, fmt.Errorf("the wrapper runs as the user id %d, so it cannot change to the run user %s (%s): it changes to the run user only as root", self, name, EnvRunUser)
	}
	return r, nil
}

func (r runUser) changes() bool { return r.credential != nil }

func (r runUser) start(cmd *exec.Cmd) {
	if !r.changes() {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Credential = r.credential
}

func (r runUser) env(environ []string) []string {
	if !r.changes() {
		return environ
	}
	return append(environ, "HOME="+r.home, "USER="+r.name, "LOGNAME="+r.name)
}

func (r runUser) give(path string) error {
	if !r.changes() {
		return nil
	}
	return os.Lchown(path, r.uid, r.gid)
}

func (r runUser) share(path string, mode os.FileMode) error {
	if r.changes() {
		if err := os.Lchown(path, 0, r.gid); err != nil {
			return err
		}
	}
	return os.Chmod(path, mode)
}

// own gives path to the run user, with mode.
func (r runUser) own(path string, mode os.FileMode) error {
	if err := r.give(path); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func (r runUser) mkdirAll(dir string) error {
	if info, err := os.Lstat(dir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
		return nil
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := r.mkdirAll(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			// Made between the Lstat and the Mkdir: check it again.
			if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
				return fmt.Errorf("%s is not a directory", dir)
			}
			return nil
		}
		return err
	}
	return r.give(dir)
}

func (r runUser) checkDir(dir string) error {
	if !r.changes() {
		return nil
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for path, child := dir, true; ; path, child = filepath.Dir(path), false {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("no owner of %s", path)
		}
		bits := r.bits(st)
		if bits&1 == 0 {
			return fmt.Errorf("the run user %s cannot reach %s, so it cannot reach the agent's socket in %s (%s)", r.name, path, dir, EnvDir)
		}
		// The owner can change the mode; a write in a directory that is
		// not sticky moves each entry; a write in dir itself adds one.
		sticky := info.Mode()&os.ModeSticky != 0
		if int(st.Uid) == r.uid || bits&2 != 0 && (child || !sticky) {
			return fmt.Errorf("the run user %s can change %s, so it could change what the wrapper (root) writes in %s (%s)", r.name, path, dir, EnvDir)
		}
		if filepath.Dir(path) == path {
			return nil
		}
	}
}

// writeSecret writes a new file at path. Then set gives the file its
// owner and mode: runUser.share or runUser.own.
func writeSecret(path string, data []byte, mode os.FileMode, set func(string, os.FileMode) error) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return set(path, mode)
}

func (r runUser) bits(st *syscall.Stat_t) uint32 {
	mode := st.Mode & 0o777
	switch {
	case int(st.Uid) == r.uid:
		return mode >> 6
	case r.inGroup(int(st.Gid)):
		return mode >> 3 & 7
	default:
		return mode & 7
	}
}

func (r runUser) inGroup(gid int) bool {
	if gid == r.gid {
		return true
	}
	if r.credential != nil {
		for _, g := range r.credential.Groups {
			if int(g) == gid {
				return true
			}
		}
	}
	return false
}
