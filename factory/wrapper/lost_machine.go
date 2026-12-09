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

const savedWorkRef = "refs/factory/saved-work"

const keptSuffix = "-kept"

var wipSubject = regexp.MustCompile(`^WIP \[skip ci\]: saved by the factory at (\S+), Run (\S+), Execution (\S+), ` +
	`reason ([a-z -]+)\. Not reviewed\.$`)

const restoreRetryWait = 2 * time.Second

type foundSave struct {
	commit, parent                  string
	at                              string
	execution, reason, subject      string
	tips                            []string
	leftOut                         []string
	subsBack, subsNotBack, subsKept []string
	changed                         bool
	otherTip                        string
	onto, branch                    string
}

type saveSource struct {
	run, ref   string
	executions []string
	subject    string
	missed     string
	saves      []string
	unrecorded string
}

var errNotRecorded = errors.New("no dev environment recorded the commit in the work-in-progress ref as its save")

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
			unrecorded = cmp.Or(unrecorded, src.run)
			save, err = nil, nil
		}
		switch {
		case err != nil && src.run != e.task.RunID:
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
	if pushed || e.environment() {
		back, err := e.branchLetsBack(ctx, environ, pushed, save, src, own+keptSuffix)
		if err != nil || !back {
			return err
		}
	}
	return e.restoreSave(ctx, environ, save, src)
}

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
	where := kept
	if err := e.keepSave(ctx, environ, save.commit, kept, e.task.CloneURL); err != nil {
		if src.run == e.task.RunID {
			return false, fmt.Errorf("keep the save %s in %s: %w", save.commit, kept, err)
		}
		fmt.Fprintf(e.log, "wrapper: keep the save %s in %s: %v\n", save.commit, kept, err)
		where = src.ref
	}
	e.tell(r, src, e.personPushed(save, where), fmt.Sprintf("did not restore the work that was not committed "+
		"from %s (%s): %s %s. The work is in %s here and in %s on the remote: git diff HEAD %s", src.run, save.at,
		branch, why, savedWorkRef, where, savedWorkRef))
	return false, nil
}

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

func (e *execution) putBack(ctx context.Context, environ []string, dir, head, tree string) error {
	for _, args := range [][]string{
		{"reset", "--quiet", "--soft", head},
		{"read-tree", "-u", "--reset", tree},
		{"reset", "--quiet", head},
		{"update-ref", "-d", savedWorkRef},
	} {
		if _, _, err := e.git(ctx, environ, dir, args...); err != nil {
			return err
		}
	}
	return nil
}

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

const unrecordedText = "its work-in-progress ref has a commit that its dev environment did not save, so it does not " +
	"come back"

func (e *execution) tell(r *dispatcherapi.Restore, src saveSource, back, line string) {
	if e.environment() {
		switch {
		case src.unrecorded != "":
			e.addShellNote("did not restore the work of " + src.unrecorded + ": " + unrecordedText + "; " + line)
		case src.missed != "":
			e.addShellNote("the save at the end of " + src.missed + " failed, or was not made: " + line)
		default:
			e.addShellNote(line)
		}
	} else {
		e.lostNote = lostNote(r, back)
	}
}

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
	e.addShellNote(line)
}

func (e *execution) wipRefOf(own, runID string) (string, error) {
	if runID == e.task.RunID {
		return own, nil
	}
	if !plainRunID.MatchString(runID) {
		return "", fmt.Errorf("the Run id %q cannot be part of a ref name", runID)
	}
	return strings.TrimSuffix(own, e.task.RunID) + runID, nil
}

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
