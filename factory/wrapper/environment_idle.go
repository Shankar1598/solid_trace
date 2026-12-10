package wrapper

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const environmentWarning = 10 * time.Minute

const presenceEvery = 15 * time.Second

type presence struct {
	attached      int
	logins        []string
	idleSuspended bool
	noShell       bool
}

type environmentLimits struct{ idle, total, warning time.Duration }

type environmentClock struct {
	start                   time.Time
	idleSince               time.Time
	warnedIdle, warnedTotal bool
}

func newEnvironmentClock(start time.Time, used time.Duration) environmentClock {
	return environmentClock{start: start.Add(-used), idleSince: start}
}

type environmentStep struct{ warning, end string }

func (c environmentClock) next(p presence, now time.Time, l environmentLimits) (environmentClock, environmentStep) {
	if p.idleSuspended || p.attached > 0 || len(p.logins) > 0 {
		c.idleSince, c.warnedIdle = now, false
	}
	total, idle := now.Sub(c.start), now.Sub(c.idleSince)
	switch {
	case total >= l.total:
		return c, environmentStep{end: fmt.Sprintf("the total limit of %s passed", span(l.total))}
	case idle >= l.idle:
		return c, environmentStep{end: fmt.Sprintf("the dev environment was idle for %s (the idle limit): no hc attach "+
			"or connect and no login session on its machine", span(l.idle))}
	}
	const after = " At the end, the work that you did not commit is saved, and the database state is lost."
	var step environmentStep
	switch {
	case p.noShell:
	case !c.warnedTotal && warnAt(total, l.total, l.warning):
		c.warnedTotal = true
		step.warning = fmt.Sprintf("This dev environment ends in %s, at its total limit of %s.", span(l.total-total),
			span(l.total)) + after
	case !c.warnedIdle && warnAt(idle, l.idle, l.warning):
		c.warnedIdle = true
		step.warning = fmt.Sprintf("This dev environment ends in %s: no one was attached or logged in for %s (the idle "+
			"limit is %s). Attach to keep it.", span(l.idle-idle), span(idle), span(l.idle)) + after
	}
	return c, step
}

func warnAt(passed, limit, warning time.Duration) bool {
	return passed > 0 && passed >= limit-min(warning, limit)
}

func span(d time.Duration) string {
	s := d.Round(time.Second).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

type machine struct{ root string }

func machineAt(root string) machine {
	if root == "" {
		root = "/"
	}
	return machine{root: filepath.Clean(root)}
}

func (m machine) path(p string) string { return filepath.Join(m.root, p) }

func (m machine) people() (presence, error) {
	var p presence
	entries, err := os.ReadDir(m.path("proc"))
	if err != nil {
		return p, err
	}
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(m.path("proc"), entry.Name(), "cmdline"))
		if err == nil && hcAttached(strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")) {
			p.attached++
		}
	}
	b, err := os.ReadFile(m.path("run/utmp"))
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	p.logins = loginSessions(b, func(pid int) bool {
		_, err := os.Stat(filepath.Join(m.path("proc"), strconv.Itoa(pid)))
		return err == nil
	})
	return p, nil
}

// hcAttached is true for a person's hc attach in a terminal, and for the
// Herdr app's hc connect.
func hcAttached(args []string) bool {
	if len(args) < 2 || (args[1] != "attach" && args[1] != "connect") {
		return false
	}
	program := filepath.Base(args[0])
	return program == "hc" || program == "herdr-core"
}

// The parts of a utmp record (glibc's struct utmp on Linux, 64-bit and
// 32-bit alike).
const (
	utmpRecord      = 384
	utmpUserProcess = 7
	utmpLine        = 8
	utmpLineEnd     = 40
)

func loginSessions(b []byte, alive func(pid int) bool) []string {
	var ttys []string
	for off := 0; off+utmpRecord <= len(b); off += utmpRecord {
		r := b[off : off+utmpRecord]
		if int16(binary.NativeEndian.Uint16(r[0:2])) != utmpUserProcess {
			continue
		}
		pid := int(int32(binary.NativeEndian.Uint32(r[4:8])))
		line, _, _ := strings.Cut(string(r[utmpLine:utmpLineEnd]), "\x00")
		if line == "" || (pid > 0 && !alive(pid)) {
			continue
		}
		ttys = append(ttys, line)
	}
	return ttys
}

var terminal = regexp.MustCompile(`^(pts/[0-9]+|tty[0-9]+)$`)

// ttyOf is the controlling terminal of the process pid, such as pts/3,
// from the tty_nr field of proc/<pid>/stat. Each user can read that file:
// the link proc/<pid>/fd/0 of the run user's process needs CAP_SYS_PTRACE,
// which root in a container can lack.
func (m machine) ttyOf(pid int) (string, bool) {
	b, err := os.ReadFile(filepath.Join(m.path("proc"), strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", false
	}
	// The command name in parentheses can hold spaces: the fields start
	// after its last ')'. Then: state, ppid, pgrp, session, tty_nr.
	end := bytes.LastIndexByte(b, ')')
	if end < 0 {
		return "", false
	}
	fields := strings.Fields(string(b[end+1:]))
	if len(fields) < 5 {
		return "", false
	}
	nr, err := strconv.ParseUint(fields[4], 10, 32)
	if err != nil || nr == 0 {
		return "", false
	}
	major, minor := (nr>>8)&0xfff, (nr&0xff)|((nr>>12)&0xfff00)
	var tty string
	switch {
	case major >= 136 && major <= 143: // Unix 98 pseudo-terminals
		tty = "pts/" + strconv.FormatUint((major-136)<<8|minor, 10)
	case major == 4 && minor < 64: // virtual consoles
		tty = "tty" + strconv.FormatUint(minor, 10)
	default:
		return "", false
	}
	return tty, terminal.MatchString(tty)
}

func (m machine) write(tty, text string) error {
	if !terminal.MatchString(tty) {
		return fmt.Errorf("%q is not a terminal", tty)
	}
	f, err := os.OpenFile(m.path("dev/"+tty), os.O_WRONLY|os.O_APPEND|syscall.O_NOCTTY|syscall.O_NONBLOCK|
		syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
