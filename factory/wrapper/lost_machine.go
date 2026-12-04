package wrapper

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const savedWorkRef = "refs/factory/saved-work"

const keptSuffix = "-kept"

var wipSubject = regexp.MustCompile(`^WIP \[skip ci\]: saved by the factory at (\S+), Run (\S+), Execution (\S+), ` +
	`reason ([a-z -]+)\. Not reviewed\.$`)

const restoreRetryWait = 2 * time.Second

type foundSave struct {
	commit, parent    string
	at                string
	execution, reason string
	tips              []string
	leftOut           []string
	submodules        bool
	changed           bool
	otherTip          string
}

func (e *execution) restoreWork(ctx context.Context, environ []string, pushed bool) error {
	r := e.task.Restore
	if r == nil {
		return nil
	}
	ref, err := e.wipRef()
	if err != nil {
		e.lostNote = lostNote(r, e.notRestored("the Run has no work-in-progress ref ("+err.Error()+")"))
		return nil
	}
	save, err := e.findSave(ctx, environ, ref, r.Executions)
	if err != nil {
		return fmt.Errorf("restore the work-in-progress save from %s: %w", ref, err)
	}
	if save == nil {
		switch {
		case r.SaveFailed:
			e.lostNote = lostNote(r, e.notRestored("the save at the end of the take-over failed, or was not made"))
		case r.Reason != dispatcherapi.TakeOverEnded:
			e.lostNote = lostNote(r, e.notRestored("no save of the lost Execution is in "+ref))
		}
		return nil
	}
	if pushed {
		_, code, err := e.git(ctx, environ, e.checkout, "merge-base", "--is-ancestor", e.startTip, save.parent)
		switch {
		case code == 1 && slices.Contains(save.tips, e.startTip):
			save.otherTip = e.startTip
		case code == 1:
			fmt.Fprintf(e.log, "wrapper: a person pushed to %s after the save %s: no restore\n", e.task.Branch, save.commit)
			kept := ref + keptSuffix
			if err := e.keepSave(ctx, environ, save.commit, kept); err != nil {
				return fmt.Errorf("keep the save %s in %s: %w", save.commit, kept, err)
			}
			e.lostNote = lostNote(r, e.personPushed(save, kept))
			return nil
		case err != nil:
			return fmt.Errorf("compare the Run's branch with the save: %w", err)
		}
	}
	for _, args := range [][]string{
		{"reset", "--quiet", "--soft", save.parent},
		{"read-tree", "-u", "--reset", save.commit},
		{"reset", "--quiet", save.parent},
		{"update-ref", "-d", savedWorkRef},
	} {
		if _, _, err := e.git(ctx, environ, e.checkout, args...); err != nil {
			return fmt.Errorf("restore the save %s: %w", save.commit, err)
		}
	}
	fmt.Fprintf(e.log, "wrapper: restored the save %s: the Run's branch is at %s\n", save.commit, save.parent)
	e.lostNote = lostNote(r, e.restored(r, save, ref))
	return nil
}

func (e *execution) keepSave(ctx context.Context, environ []string, commit, kept string) error {
	run, done, err := e.pushRepository(ctx, environ)
	if err != nil {
		return err
	}
	defer done()
	push := []string{"push", "--quiet", "--no-verify", "--force", "--", e.task.CloneURL, commit + ":" + kept}
	if err = run(push...); err == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return err
	case <-time.After(restoreRetryWait):
	}
	return run(push...)
}

func (e *execution) findSave(ctx context.Context, environ []string, ref string, executions []string) (*foundSave, error) {
	out, code, err := e.gitTwice(ctx, environ, "ls-remote", "--exit-code", "origin", ref)
	if code == 2 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	commit := ""
	for _, line := range strings.Split(out, "\n") {
		if id, name, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && name == ref && objectID(id) {
			commit = id
		}
	}
	if commit == "" {
		return nil, nil
	}
	if _, _, err := e.gitTwice(ctx, environ, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules",
		"--no-write-fetch-head", "origin", "+"+ref+":"+savedWorkRef); err != nil {
		return nil, err
	}
	raw, _, err := e.git(ctx, environ, e.checkout, "cat-file", "commit", savedWorkRef)
	if err != nil {
		return nil, err
	}
	header, message, _ := strings.Cut(raw, "\n\n")
	save := &foundSave{}
	var parents []string
	for _, line := range strings.Split(header, "\n") {
		if p, ok := strings.CutPrefix(line, "parent "); ok {
			parents = append(parents, p)
		}
	}
	if len(parents) == 1 {
		save.parent = parents[0]
	}
	subject, body, _ := strings.Cut(message, "\n")
	m := wipSubject.FindStringSubmatch(subject)
	if m == nil || m[2] != e.task.RunID || !slices.Contains(executions, m[3]) || !objectID(save.parent) {
		fmt.Fprintf(e.log, "wrapper: %s is not a save of the lost Execution: %q\n", ref, subject)
		_, _, _ = e.git(ctx, environ, e.checkout, "update-ref", "-d", savedWorkRef)
		return nil, nil
	}
	id, _, err := e.git(ctx, environ, e.checkout, "rev-parse", "--verify", savedWorkRef+"^{commit}")
	if err != nil {
		return nil, err
	}
	save.commit, save.at, save.execution, save.reason = strings.TrimSpace(id), m[1], m[3], m[4]
	save.tips, save.leftOut = tips(body), leftOut(body)
	trees, _, err := e.git(ctx, environ, e.checkout, "rev-parse", save.commit+"^{tree}", save.parent+"^{tree}")
	if err != nil {
		return nil, err
	}
	tree, parentTree, _ := strings.Cut(strings.TrimSpace(trees), "\n")
	save.changed = tree != parentTree
	entries, _, err := e.git(ctx, environ, e.checkout, "ls-tree", "-r", "-z", save.commit)
	if err != nil {
		return nil, err
	}
	for _, entry := range splitNUL(entries) {
		if strings.HasPrefix(entry, "160000 ") {
			save.submodules = true
		}
	}
	return save, nil
}

// gitTwice runs git in the checkout, and runs it a second time after a
// failure that is not code 2 (ls-remote's "no such ref"): a call to the
// forge can fail one time.
func (e *execution) gitTwice(ctx context.Context, environ []string, args ...string) (string, int, error) {
	out, code, err := e.git(ctx, environ, e.checkout, args...)
	if err == nil || code == 2 {
		return out, code, err
	}
	select {
	case <-ctx.Done():
		return out, code, err
	case <-time.After(restoreRetryWait):
	}
	return e.git(ctx, environ, e.checkout, args...)
}

func tips(body string) []string {
	body, _, _ = strings.Cut(body, "\n"+leftOutHeading+"\n")
	_, list, _ := strings.Cut(body, "\n"+tipsHeading)
	return strings.Fields(list)
}

func leftOut(body string) []string {
	_, list, ok := strings.Cut(body, "\n"+leftOutHeading+"\n")
	if !ok {
		return nil
	}
	var names []string
	for _, line := range strings.Split(list, "\n") {
		if line == "" {
			continue
		}
		if unquoted, err := strconv.Unquote(line); err == nil && strings.HasPrefix(line, `"`) {
			line = unquoted
		}
		names = append(names, line)
	}
	return names
}

func (e *execution) restored(r *dispatcherapi.Restore, s *foundSave, ref string) string {
	endSave := r.Reason == dispatcherapi.TakeOverEnded && s.reason == dispatcherapi.TakeOverEnded &&
		s.execution == r.Executions[0]
	var text string
	switch {
	case !endSave:
		when := map[string]string{reasonCheckpoint: "at the last checkpoint",
			dispatcherapi.TakeOverEnded: "at the end of the take-over"}[s.reason]
		switch {
		case when == "":
			when = "when the machine went"
		case r.Reason == dispatcherapi.TakeOverEnded && s.execution != r.Executions[0]:
			when = "before that take-over"
		}
		if r.SaveFailed {
			text = "The save at the end of the take-over failed, or was not made. "
		}
		text += fmt.Sprintf("Your work is back as the factory saved it at %s, %s. Changes after the save are not "+
			"back.", s.at, when)
	case s.changed:
		text = fmt.Sprintf("The work that was not committed at the end of the take-over by %s is back, as the factory "+
			"saved it (%s).", r.By, s.at)
	default:
		text = fmt.Sprintf("The save at the end of the take-over by %s (%s) has no changes that were not committed",
			r.By, s.at)
		if len(s.leftOut) > 0 {
			text += ", other than the files that it left out"
		}
		text += "."
	}
	text += fmt.Sprintf(" The branch %s is at %s, the commit that was HEAD at the save", e.task.Branch, short(s.parent))
	if s.changed {
		text += ", and the changes after that commit are in the working tree, not staged."
	} else {
		text += "."
	}
	if s.otherTip != "" {
		text += fmt.Sprintf(" Nobody pushed after the save, but origin/%s is at %s, with commits that the restored "+
			"branch does not have: for example, they were amended or rebased, or HEAD was on another branch at the "+
			"save. Merge origin/%s before you open the PR: the forge refuses a push with no merge.", e.task.Branch,
			short(s.otherTip), e.task.Branch)
	}
	if len(s.leftOut) > 0 {
		text += " The save left out these files, so they are not back: " + strings.Join(s.leftOut, ", ") + "."
	}
	if s.submodules {
		text += " The submodules are as the clone gives them: a submodule's saved changes are in " + ref +
			" of its own repository, and are not back."
	}
	return text
}

func (e *execution) personPushed(s *foundSave, kept string) string {
	return fmt.Sprintf("The saved work is not back: the branch %s has commits that came after the save (a person "+
		"pushed, or the last Execution did), and they win. The checkout is the branch as it is on the remote. The saved "+
		"work (from %s) is the commit %s: the ref %s in this checkout, and %s on the remote. Look at it with "+
		"'git diff HEAD %s', and take what is still necessary.", e.task.Branch, s.at, s.commit, savedWorkRef,
		kept, savedWorkRef)
}

func (e *execution) notRestored(why string) string {
	return "No saved work is back: " + why + ". The checkout is the branch " + e.task.Branch +
		" as it is on the remote, or a new branch: the changes that were not pushed are not back."
}

func lostNote(r *dispatcherapi.Restore, back string) string {
	if r.Reason == dispatcherapi.TakeOverEnded {
		return fmt.Sprintf("A message from the factory: the take-over of this Run by %s ended at %s. This is a new "+
			"Execution, with a new checkout. %s Containers, background processes, caches and the files that "+
			".gitignore excludes are gone: make them again if the work needs them.", r.By,
			r.LostAt.UTC().Format(time.RFC3339), back)
	}
	what := map[string]string{dispatcherapi.EndPreempted: "the machine of this Run's last Execution was preempted (the " +
		"cloud took it back)",
		dispatcherapi.EndMachineStopped: "the machine of this Run's last Execution stopped",
		dispatcherapi.MachineLost:       "the machine of this Run's last Execution was lost with no notice",
		dispatcherapi.WrapperLost:       "the wrapper of this Run's last Execution ended with no end call"}[r.Reason]
	if what == "" {
		what = "the machine of this Run's last Execution went (" + r.Reason + ")"
	}
	return fmt.Sprintf("A message from the factory: %s at %s. This is a "+
		"new Execution on a new machine. %s Containers, background processes, caches and the files that "+
		".gitignore excludes are gone: make them again if the work needs them. The last tool call possibly did not "+
		"finish: look at its result before you continue.", what, r.LostAt.UTC().Format(time.RFC3339), back)
}

func short(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
