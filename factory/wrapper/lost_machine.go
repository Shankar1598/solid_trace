package wrapper

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The restore after a lost machine (the spec's V6). When the machine of
// the Run's last Execution went, the task has a Restore, and the setup
// puts the work-in-progress save W back into the new checkout: the Run's
// branch at W's parent P (the HEAD at the save), the working tree equal
// to W's tree, and the changes not staged. So no WIP commit is in the
// branch's history. When the remote branch is at a commit that P does not
// have and that is not one of W's tips (execution.branchTips), a person
// pushed, and the person's push wins: no restore, and the first message
// says where the saved work is. With one of W's tips, nobody pushed: the
// work amended or rebased pushed commits, or HEAD was on another branch at
// the save. The work comes back, and the first message says that the
// remote branch has other commits. The first message also says when the
// machine went and what did not come back.
//
// After a take-over the restore is the same (dispatcherapi.TakeOverEnded):
// at its end, the wrapper saved the work that the person did not commit
// (saveTakeOver).
//
// A dev environment restores the save that the Dispatcher selects. The
// save is of its own Run, or of an earlier dev environment of the same
// person, Project and base branch (Restore.Run). The Dispatcher names
// the older saves too (Restore.Older), and the first that is in its ref
// comes back: the shell then says that the save at the end of the newest
// failed, or was not made. The clone is always of the base branch, also
// on a new VM of the same Run: the wrapper of a dev environment does not
// push the Run's branch, and the agent of a task Run can push to it. When
// the Run's branch on the remote has commits that the checkout does not
// have, the shell says so (noteRunBranch). When the base branch has
// commits that the save does not have, the branch does not win, as it
// does for a task Run. The restore merges the save onto the branch with a
// 3-way merge (mergeOnto). With no conflict, the work comes back on top of
// the branch's commits. With a conflict, the save goes to the Run's -kept
// ref.
// When the save of another Run cannot be fetched or kept, the dev
// environment starts with a clean checkout: that Run's WIP ref keeps the
// save. The first shell shows one line about the restore (shellNote). A
// dev environment has no first message.
//
// The save of each submodule comes back too, from the same ref name in
// the submodule's own repository (restoreSubmodules). Only a submodule
// save of the same save as the checkout's comes back.
//
// The restore uses only a save that one of the Restore's Executions made:
// a save of an older Execution is not the Run's last work. A dev
// environment also restores only a commit that its wrapper recorded in
// the Dispatcher before the push (Restore.Saves), of the checkout and of
// each submodule: the agent of a task Run has the forge token, and can
// push to a dev environment's WIP ref a commit with the subject of a
// save. A ref with a commit that is not recorded is as a ref with no
// save, and the shell says so. The check is on the commit that the fetch
// got, before git reads the commit, so it also covers the Run's own save
// on a new VM and the save that goes to a -kept ref. Thus on a new VM the
// checkout has only the base branch, a recorded save and the commits in
// the history of that save: no commit that the agent of a task Run pushed
// to the Run's branch or to the WIP ref. Each git command runs as the run
// user in the kill boundary, before the agent's first process, in the
// clone that the setup made.

// savedWorkRef is the local ref of the save in the checkout, when the
// restore does not put it in the working tree.
const savedWorkRef = "refs/factory/saved-work"

// keptSuffix makes the ref, after the WIP ref's name, that keeps the save
// of a lost Execution when a person's push wins over it. The Forge's
// DeleteWIP deletes it with the WIP ref.
const keptSuffix = "-kept"

// wipSubject is the first line of a WIP commit's message (see
// wipSaver.run).
var wipSubject = regexp.MustCompile(`^WIP \[skip ci\]: saved by the factory at (\S+), Run (\S+), Execution (\S+), ` +
	`reason ([a-z -]+)\. Not reviewed\.$`)

// restoreRetryWait is the wait before the second try of a git command
// that reaches the forge.
const restoreRetryWait = 2 * time.Second

// foundSave is the work-in-progress save that a restore found.
type foundSave struct {
	commit, parent string
	at             string
	// execution made the save. subject is the first line of its
	// message.
	execution, reason, subject string
	// tips are the branchTips at the save.
	tips    []string
	leftOut []string
	// subsBack and subsNotBack are the submodules whose save came back,
	// and those whose restore failed (restoreSubmodules). subsKept are
	// the submodules whose save did not merge onto the branch's new
	// commit of the submodule, each with where its save is.
	subsBack, subsNotBack, subsKept []string
	// changed is true when the save's tree is not its parent's: the save
	// has changes that were not committed.
	changed bool
	// otherTip is the tip of the remote branch that the restored branch
	// does not have ("": it has it).
	otherTip string
	// onto is the merged tree when a dev environment's save comes back on
	// top of the commits of branch that came after it (mergeOnto). "": the
	// save comes back at its parent.
	onto, branch string
}

// saveSource is where a restore finds the save: the work-in-progress ref
// ref of the Run run, with a save of one of its Executions executions.
// For a submodule, subject is the subject of the checkout's save: the
// submodule's save must be of that same save. A save pushes a submodule
// only when it changed, so the submodule's ref can have an older save,
// of work that a person committed or discarded after it.
type saveSource struct {
	run, ref   string
	executions []string
	subject    string
	// missed is the Run of the newest Restore of a dev environment when
	// its ref had no save, and this source is an older one ("": none).
	missed string
	// saves are the commits that the dev environment's wrapper recorded
	// (dispatcherapi.Restore.Saves): a dev environment restores only one
	// of them.
	saves []string
	// unrecorded is the first Run of the Restore whose ref has a commit
	// that is not recorded ("": none).
	unrecorded string
}

// errNotRecorded is why a dev environment does not restore the commit in
// a WIP ref: no wrapper of a dev environment recorded it as a save. The
// agent of a task Run has the forge token, and can push a commit of its
// choice, with the subject of a save, to the WIP ref of any Run.
var errNotRecorded = errors.New("no dev environment recorded the commit in the work-in-progress ref as its save")

// restoreWork restores the save of the lost machine into the checkout,
// and makes the first message's note. pushed is true when the clone is of
// the remote Run's branch (at e.startTip). An error fails the setup: an
// Execution that starts with no saved work while the save is on the forge
// could overwrite the save with its first checkpoint. A dev environment
// restores the first of the Restore and its Older whose ref has a save.
func (e *execution) restoreWork(ctx context.Context, environ []string, pushed bool) error {
	r := e.task.Restore
	if r == nil {
		return nil
	}
	candidates := []dispatcherapi.Restore{*r}
	if e.environment() {
		candidates = append(candidates, r.Older...)
	}
	own, ownErr := e.wipRef()
	var first saveSource
	var src saveSource
	var save *foundSave
	unrecorded := ""
	for i, c := range candidates {
		src = saveSource{run: cmp.Or(c.Run, e.task.RunID), executions: c.Executions, missed: first.run,
			saves: c.Saves, unrecorded: unrecorded}
		err := ownErr
		if err == nil {
			src.ref, err = e.wipRefOf(own, src.run)
		}
		if err != nil {
			e.tell(r, src, e.notRestored("the Run has no work-in-progress ref ("+err.Error()+")"),
				"did not restore the work of "+src.run+": "+err.Error())
			return nil
		}
		if i == 0 {
			first = src
		}
		save, err = e.findSave(ctx, environ, e.checkout, src)
		if errors.Is(err, errNotRecorded) {
			// As no save: the restore continues with the older saves.
			unrecorded = cmp.Or(unrecorded, src.run)
			save, err = nil, nil
		}
		switch {
		case err != nil && src.run != e.task.RunID:
			// The save of another Run is not this Run's work, and that Run's
			// WIP ref keeps it: this Run starts with a clean checkout.
			fmt.Fprintf(e.log, "wrapper: fetch the save of %s from %s: %v\n", src.run, src.ref, err)
			_, _, _ = e.git(ctx, environ, e.checkout, "update-ref", "-d", savedWorkRef)
			e.tell(r, src, e.notRestored("the save of "+src.run+" could not be fetched"), "did not restore the work of "+
				src.run+": its save in "+src.ref+" could not be fetched ("+err.Error()+")")
			return nil
		case err != nil:
			return fmt.Errorf("restore the work-in-progress save from %s: %w", src.ref, err)
		}
		if save != nil {
			if c.SaveFailed && e.environment() {
				// The save is a checkpoint from before the end.
				src.missed = cmp.Or(src.missed, src.run)
			}
			break
		}
		fmt.Fprintf(e.log, "wrapper: %s has no save of %s\n", src.ref, strings.Join(src.executions, ", "))
	}
	if save == nil {
		first.unrecorded = unrecorded
		e.tellNoSave(r, first)
		return nil
	}
	// The clone of a dev environment is of its base branch: a commit on
	// it that the save does not have came after the save.
	if pushed || e.environment() {
		back, err := e.branchLetsBack(ctx, environ, pushed, save, src, own+keptSuffix)
		if err != nil || !back {
			return err
		}
	}
	return e.restoreSave(ctx, environ, save, src)
}

// tellNoSave tells that src has no save to restore: none is in its ref,
// or the save at the end of a take-over failed. A take-over or a dev
// environment that left no work that was not committed made no save.
func (e *execution) tellNoSave(r *dispatcherapi.Restore, src saveSource) {
	switch {
	case src.unrecorded != "":
		e.tell(r, saveSource{}, e.notRestored("no save that a dev environment recorded is in its ref"),
			"did not restore the work of "+src.unrecorded+": "+unrecordedText)
	case r.SaveFailed:
		e.tell(r, src, e.notRestored("the save at the end of the take-over failed, or was not made"),
			"did not restore the work of "+src.run+": its save at the end failed, or was not made")
	case r.Reason != dispatcherapi.TakeOverEnded && r.Reason != dispatcherapi.EnvironmentEnded:
		e.tell(r, src, e.notRestored("no save of the lost Execution is in "+src.ref),
			"did not restore the work of "+src.run+": no save of it is in "+src.ref)
	}
}

// branchLetsBack compares the branch of the clone with the save, and is
// true when the save can come back. When the branch has commits after the
// save, a task Run's branch wins: the save goes to the ref kept of the
// Run, which no save replaces, and the restore tells where it is. A dev
// environment merges the save onto those commits (mergeOnto, save.onto):
// only a conflict keeps the save in the ref kept.
func (e *execution) branchLetsBack(ctx context.Context, environ []string, pushed bool, save *foundSave,
	src saveSource, kept string) (bool, error) {
	r := e.task.Restore
	_, code, err := e.git(ctx, environ, e.checkout, "merge-base", "--is-ancestor", e.startTip, save.parent)
	switch {
	case err == nil:
		return true, nil
	case code == 1 && slices.Contains(save.tips, e.startTip):
		save.otherTip = e.startTip
		return true, nil
	case code != 1:
		return false, fmt.Errorf("compare the Run's branch with the save: %w", err)
	}
	branch := e.task.Branch
	if !pushed {
		branch = cmp.Or(e.task.BaseBranch, "the default branch")
	}
	why := "has commits that came after the save"
	if e.environment() {
		var conflict string
		if save.onto, conflict = e.mergeOnto(ctx, environ, e.checkout, e.startTip, save.commit); save.onto != "" {
			save.branch = branch
			return true, nil
		}
		why = "has commits that came after the save, and " + conflict
	}
	fmt.Fprintf(e.log, "wrapper: %s %s %s: no restore\n", branch, why, save.commit)
	// where is the ref on the remote that keeps the save.
	where := kept
	if err := e.keepSave(ctx, environ, save.commit, kept, e.task.CloneURL); err != nil {
		if src.run == e.task.RunID {
			return false, fmt.Errorf("keep the save %s in %s: %w", save.commit, kept, err)
		}
		// No save of this Run replaces the WIP ref of the other Run.
		fmt.Fprintf(e.log, "wrapper: keep the save %s in %s: %v\n", save.commit, kept, err)
		where = src.ref
	}
	e.tell(r, src, e.personPushed(save, where), fmt.Sprintf("did not restore the work that was not committed "+
		"from %s (%s): %s %s. The work is in %s here and in %s on the remote: git diff HEAD %s", src.run, save.at,
		branch, why, savedWorkRef, where, savedWorkRef))
	return false, nil
}

// mergeOnto merges the save commit onto the commit head of the
// repository dir with a 3-way merge, whose base is the commit that the
// two have in common. It gives the merged tree, or "" and why the merge
// cannot be done: a conflict, or a merge that git refuses, such as of
// two histories with no commit in common (a rewritten branch). A merge
// that cannot be done is the same as a conflict: the save is kept. It
// changes no file of the repository.
func (e *execution) mergeOnto(ctx context.Context, environ []string, dir, head, commit string) (tree, why string) {
	out, code, err := e.git(ctx, environ, dir, "merge-tree", "--write-tree", "--no-messages", head, commit)
	if code == 1 {
		return "", "they conflict with it"
	}
	if err == nil {
		for _, line := range strings.Split(out, "\n") {
			if tree := strings.TrimSpace(line); objectID(tree) {
				return tree, ""
			}
		}
		err = fmt.Errorf("git merge-tree gave no tree: %q", out)
	}
	fmt.Fprintf(e.log, "wrapper: merge the save %s onto %s in %s: %v\n", commit, head, dir, err)
	return "", "the save cannot be merged onto them (" + lastLines(err.Error(), 1) + ")"
}

// restoreSave puts the save back into the checkout, then the saves of the
// submodules, and tells what came back. After mergeOnto, the branch
// stays at the clone's HEAD, and the merged tree is the working tree.
func (e *execution) restoreSave(ctx context.Context, environ []string, save *foundSave, src saveSource) error {
	r := e.task.Restore
	head, tree := save.parent, save.commit
	if save.onto != "" {
		head, tree = e.startTip, save.onto
	}
	if err := e.putBack(ctx, environ, e.checkout, head, tree); err != nil {
		return fmt.Errorf("restore the save %s: %w", save.commit, err)
	}
	fmt.Fprintf(e.log, "wrapper: restored the save %s: the Run's branch is at %s\n", save.commit, head)
	src.subject = save.subject
	save.subsBack, save.subsNotBack, save.subsKept = e.restoreSubmodules(ctx, environ, e.checkout, save.commit,
		save.onto, src, 1)
	line := fmt.Sprintf("restored the work that was not committed from %s (%s)", src.run, save.at)
	if save.onto != "" {
		line += fmt.Sprintf(", on top of %s at %s: %s has commits that came after the save", save.branch, short(head),
			save.branch)
		if _, _, err := e.git(ctx, environ, e.checkout, "merge-base", "--is-ancestor", save.parent, head); err != nil {
			line += fmt.Sprintf(". The commits of the save that %s does not have are changes that are not committed "+
				"now", save.branch)
		}
	}
	if len(save.subsNotBack) > 0 {
		line += "; not the work of the submodules " + strings.Join(save.subsNotBack, ", ")
	}
	if len(save.subsKept) > 0 {
		line += fmt.Sprintf("; not the work of the submodules %s: it does not merge onto the commit of each one "+
			"that %s has now, so each one is at that commit", strings.Join(save.subsKept, ", "), save.branch)
	}
	e.tell(r, src, e.restored(r, save, src.ref), line)
	return nil
}

// putBack puts a save into the repository dir, the checkout or a
// submodule: the branch at head, the working tree equal to tree, and the
// changes after head not staged.
func (e *execution) putBack(ctx context.Context, environ []string, dir, head, tree string) error {
	for _, args := range [][]string{
		// The branch at head, with the index and the working tree as they
		// are.
		{"reset", "--quiet", "--soft", head},
		// The index and the working tree equal to tree: each file of the
		// clone that tree does not have goes.
		{"read-tree", "-u", "--reset", tree},
		// The index at head again: the changes after head are not staged.
		{"reset", "--quiet", head},
		{"update-ref", "-d", savedWorkRef},
	} {
		if _, _, err := e.git(ctx, environ, dir, args...); err != nil {
			return err
		}
	}
	return nil
}

// restoreSubmodules puts back the save of each submodule of the save
// commit of the repository dir that has a checkout, from the same ref
// name in the submodule's own repository, and then of the submodules in
// it, to submoduleDepth (depth 1 is a submodule of the checkout). back
// and notBack are the paths in the checkout of the submodules whose save
// came back, and of those whose restore failed. A submodule with no save
// of the Run had no changes.
//
// onto is the tree that the save of dir merged onto ("": the save came
// back at its parent). When its commit of a submodule is not the
// submodule save's parent, and does not come before it, the branch moved
// the submodule: the save merges onto that commit with a 3-way merge, as
// the checkout's save does (mergeOnto). When it does not merge, the
// submodule stays at that commit, its save goes to the Run's -kept ref in
// the submodule's own repository, and kept has the path with where the
// save is.
func (e *execution) restoreSubmodules(ctx context.Context, environ []string, dir, commit, onto string, src saveSource,
	depth int) (back, notBack, kept []string) {
	if depth > submoduleDepth {
		return nil, nil, nil
	}
	entries, _, err := e.git(ctx, environ, dir, "ls-tree", "-r", "-z", commit)
	if err != nil {
		fmt.Fprintf(e.log, "wrapper: read the submodules of the save %s: %v\n", commit, err)
		return nil, nil, nil
	}
	for _, entry := range splitNUL(entries) {
		meta, path, ok := strings.Cut(entry, "\t")
		if !ok || !strings.HasPrefix(meta, "160000 ") || !plainParts(strings.Split(path, "/")) {
			continue
		}
		sub := filepath.Join(dir, path)
		name := strings.TrimPrefix(sub, e.checkout+"/")
		if _, ok := submoduleGitDir(sub); !ok {
			continue
		}
		save, err := e.findSave(ctx, environ, sub, src)
		subOnto, where := "", ""
		if err == nil && save != nil {
			head, tree := save.parent, save.commit
			if link := e.movedSubmodule(ctx, environ, dir, onto, path, save.parent); link != "" {
				var why string
				if subOnto, why = e.mergeOnto(ctx, environ, sub, link, save.commit); subOnto == "" {
					where = e.keepSubmoduleSave(ctx, environ, sub, save.commit, src)
					fmt.Fprintf(e.log, "wrapper: the save %s of the submodule %s does not merge onto %s (%s): it is "+
						"in %s\n", save.commit, name, link, why, where)
				}
				head, tree = link, subOnto
			}
			if where == "" {
				err = e.putBack(ctx, environ, sub, head, tree)
			}
		}
		switch {
		case err != nil:
			fmt.Fprintf(e.log, "wrapper: the restore of the submodule %s: %v\n", name, err)
			notBack = append(notBack, name)
		case where != "":
			kept = append(kept, name+" (in "+where+")")
		case save != nil:
			fmt.Fprintf(e.log, "wrapper: restored the save %s of the submodule %s\n", save.commit, name)
			back = append(back, name)
			b, n, k := e.restoreSubmodules(ctx, environ, sub, save.commit, subOnto, src, depth+1)
			back, notBack, kept = append(back, b...), append(notBack, n...), append(kept, k...)
		}
	}
	return back, notBack, kept
}

// movedSubmodule is the commit of the submodule at path in the tree onto
// of the repository dir, when the branch moved the submodule away from
// parent, the parent of the submodule's save: the commit is not parent,
// and parent does not have it. It is "" with no onto, and when the
// submodule did not move.
func (e *execution) movedSubmodule(ctx context.Context, environ []string, dir, onto, path, parent string) string {
	if onto == "" {
		return ""
	}
	out, _, err := e.git(ctx, environ, dir, "ls-tree", "-z", onto, "--", path)
	fields := strings.Fields(strings.TrimSuffix(out, "\x00"))
	if err != nil || len(fields) < 3 || fields[0] != "160000" || !objectID(fields[2]) || fields[2] == parent {
		return ""
	}
	sub := filepath.Join(dir, path)
	if _, _, err := e.git(ctx, environ, sub, "merge-base", "--is-ancestor", fields[2], parent); err == nil {
		return ""
	}
	return fields[2]
}

// keepSubmoduleSave pushes the save commit of the submodule sub to the
// Run's -kept ref in the submodule's own repository, and gives where the
// save is: that ref, else the ref of src when it is another Run's (no
// save of this Run replaces it), else savedWorkRef in the submodule.
func (e *execution) keepSubmoduleSave(ctx context.Context, environ []string, sub, commit string, src saveSource) string {
	own, err := e.wipRef()
	if err != nil {
		return savedWorkRef + " of the submodule"
	}
	kept := own + keptSuffix
	gitDir, _ := submoduleGitDir(sub)
	raw, _, err := e.git(ctx, environ, sub, "config", "--get", "remote.origin.url")
	var url string
	if err == nil {
		url, err = e.submoduleURL(strings.TrimSpace(raw), e.task.CloneURL)
	}
	if err == nil {
		err = e.keepSave(ctx, environ, commit, kept, url, filepath.Join(gitDir, "objects"))
	}
	if err == nil {
		return kept + " of its own repository"
	}
	fmt.Fprintf(e.log, "wrapper: keep the save %s of the submodule %s in %s: %v\n", commit, sub, kept, err)
	if src.run != e.task.RunID {
		return src.ref + " of its own repository"
	}
	return savedWorkRef + " of the submodule"
}

// unrecordedText is what the shell says of a WIP ref whose commit no dev
// environment recorded (errNotRecorded).
const unrecordedText = "its work-in-progress ref has a commit that its dev environment did not save, so it does not " +
	"come back"

// tell keeps what the restore did: for a dev environment, the line that
// its first shell shows, else the first message to the agent, with back.
// The line says first when the save at the end of src.missed is not
// there, or when the ref of src.unrecorded has a commit that is not
// recorded.
func (e *execution) tell(r *dispatcherapi.Restore, src saveSource, back, line string) {
	if e.environment() {
		switch {
		case src.unrecorded != "":
			e.shellNote = "SolidTrace: did not restore the work of " + src.unrecorded + ": " + unrecordedText + "; " + line
		case src.missed != "":
			e.shellNote = "SolidTrace: the save at the end of " + src.missed + " failed, or was not made: " + line
		default:
			e.shellNote = "SolidTrace: " + line
		}
	} else {
		e.lostNote = lostNote(r, back)
	}
}

// noteRunBranch adds to the shell's line of a dev environment when the
// Run's branch on the remote has commits that the checkout does not
// have: the clone is of the base branch, not of the Run's branch. The
// commits can be a person's push after the last save, or the push of an
// agent. The person looks at them, and takes what is necessary.
func (e *execution) noteRunBranch(ctx context.Context, environ []string) {
	remote := "origin/" + e.task.Branch
	tip, _, err := e.git(ctx, environ, e.checkout, "rev-parse", "--verify", "--quiet",
		"refs/remotes/"+remote+"^{commit}")
	if err != nil {
		return
	}
	if _, code, _ := e.git(ctx, environ, e.checkout, "merge-base", "--is-ancestor", strings.TrimSpace(tip),
		"HEAD"); code != 1 {
		return
	}
	line := fmt.Sprintf("did not check out the Run's branch %s: it has commits that this checkout does not have. "+
		"A dev environment starts from %s and its last save, because an agent can push to the Run's branch. "+
		"Look at the commits with: git log HEAD..%s", e.task.Branch, cmp.Or(e.task.BaseBranch, "the default branch"),
		remote)
	if e.shellNote == "" {
		e.shellNote = "SolidTrace: " + line
	} else {
		e.shellNote += "; " + line
	}
}

// wipRefOf is the work-in-progress ref of the Run runID, in the same
// place as own, the task's own (wipRef).
func (e *execution) wipRefOf(own, runID string) (string, error) {
	if runID == e.task.RunID {
		return own, nil
	}
	if !plainRunID.MatchString(runID) {
		return "", fmt.Errorf("the Run id %q cannot be part of a ref name", runID)
	}
	return strings.TrimSuffix(own, e.task.RunID) + runID, nil
}

// keepSave pushes the fetched save commit to the ref kept of the
// repository url, in the same way as the push before the end (as the
// wrapper's user, with no configuration of the checkout), and a second
// time after a failure. objects are the object folders that have the
// commit (none: the checkout's).
func (e *execution) keepSave(ctx context.Context, environ []string, commit, kept, url string, objects ...string) error {
	run, done, err := e.pushRepository(ctx, environ, objects...)
	if err != nil {
		return err
	}
	defer done()
	push := []string{"push", "--quiet", "--no-verify", "--force", "--", url, commit + ":" + kept}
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

// findSave finds the save of src in the remote origin of the repository
// dir (the checkout or a submodule), fetches it to savedWorkRef, and gives
// it when one of src's Executions made it (nil: none).
func (e *execution) findSave(ctx context.Context, environ []string, dir string, src saveSource) (*foundSave, error) {
	ref := src.ref
	out, code, err := e.gitTwice(ctx, environ, dir, "ls-remote", "--exit-code", "origin", ref)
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
	if _, _, err := e.gitTwice(ctx, environ, dir, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules",
		"--no-write-fetch-head", "origin", "+"+ref+":"+savedWorkRef); err != nil {
		return nil, err
	}
	// The commit that the fetch got: the ref can have moved after
	// ls-remote.
	id, _, err := e.git(ctx, environ, dir, "rev-parse", "--verify", savedWorkRef+"^{commit}")
	if err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if e.environment() && !slices.Contains(src.saves, id) {
		fmt.Fprintf(e.log, "wrapper: %s in %s is at %s, which no dev environment recorded as its save\n", ref, dir, id)
		_, _, _ = e.git(ctx, environ, dir, "update-ref", "-d", savedWorkRef)
		return nil, errNotRecorded
	}
	raw, _, err := e.git(ctx, environ, dir, "cat-file", "commit", id)
	if err != nil {
		return nil, err
	}
	header, message, _ := strings.Cut(raw, "\n\n")
	// A save has one parent: the HEAD at the save.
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
	if m == nil || m[2] != src.run || !slices.Contains(src.executions, m[3]) || !objectID(save.parent) {
		fmt.Fprintf(e.log, "wrapper: %s is not a save of the lost Execution: %q\n", ref, subject)
		_, _, _ = e.git(ctx, environ, dir, "update-ref", "-d", savedWorkRef)
		return nil, nil
	}
	if src.subject != "" && subject != src.subject {
		fmt.Fprintf(e.log, "wrapper: %s in %s is not of the checkout's save %q: %q\n", ref, dir, src.subject, subject)
		_, _, _ = e.git(ctx, environ, dir, "update-ref", "-d", savedWorkRef)
		return nil, nil
	}
	save.commit, save.at, save.execution, save.reason = id, m[1], m[3], m[4]
	save.subject = subject
	save.tips, save.leftOut = tips(body), leftOut(body)
	trees, _, err := e.git(ctx, environ, dir, "rev-parse", save.commit+"^{tree}", save.parent+"^{tree}")
	if err != nil {
		return nil, err
	}
	tree, parentTree, _ := strings.Cut(strings.TrimSpace(trees), "\n")
	save.changed = tree != parentTree
	return save, nil
}

// gitTwice runs git in the repository dir, and runs it a second time
// after a failure that is not code 2 (ls-remote's "no such ref"): a call
// to the forge can fail one time.
func (e *execution) gitTwice(ctx context.Context, environ []string, dir string, args ...string) (string, int, error) {
	out, code, err := e.git(ctx, environ, dir, args...)
	if err == nil || code == 2 {
		return out, code, err
	}
	select {
	case <-ctx.Done():
		return out, code, err
	case <-time.After(restoreRetryWait):
	}
	return e.git(ctx, environ, dir, args...)
}

// tips are the commits of a WIP commit's message after tipsHeading. A
// wrapper from before v0.28.0 wrote none.
func tips(body string) []string {
	body, _, _ = strings.Cut(body, "\n"+leftOutHeading+"\n")
	_, list, _ := strings.Cut(body, "\n"+tipsHeading)
	return strings.Fields(list)
}

// leftOut are the names of a WIP commit's message after leftOutHeading.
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

// The parts of the first message after a lost machine or a take-over.

func (e *execution) restored(r *dispatcherapi.Restore, s *foundSave, ref string) string {
	// endSave: the save is the one at the end of the take-over that ended
	// the last Execution, so it has all the work of that take-over.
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
	if len(s.subsBack) > 0 {
		text += " The saved changes of the submodules " + strings.Join(s.subsBack, ", ") + " are back too, in the " +
			"same way."
	}
	if len(s.subsNotBack) > 0 {
		text += " The saved changes of the submodules " + strings.Join(s.subsNotBack, ", ") + " are not back: " +
			"they are in " + ref + " of each one's own repository."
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

// lostNote is the first message after a lost machine or a take-over.
// EventStore reads its start, so that the title and the current step of
// the Agent session do not show it as a message of a person (runTask).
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

// short is the first 12 characters of a commit id.
func short(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
