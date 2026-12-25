package dispatcher

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
)

const maxPRTitle = 255

func (d *Dispatcher) pr(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var text dispatcherapi.PRText
	if !decode(w, r, &text, "the body must be a JSON object with title and description") {
		return
	}
	text.Title = strings.TrimSpace(text.Title)
	text.Description = strings.TrimSpace(text.Description)
	if problem := checkPRText(text); problem != "" {
		writeProblem(w, http.StatusBadRequest, problem)
		return
	}
	if e.state != dispatcherapi.ExecutionRunning {
		writeProblem(w, http.StatusConflict, "the Execution is not running: "+errEnded.Error()+" or has not started")
		return
	}
	defer d.prLocks.lock(e.runID)()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), dispatcherapi.PRBudget)
	defer cancel()
	target, err := d.store.prTarget(e.runID)
	if err != nil {
		d.serverError(w, "read the Run's PR", err)
		return
	}
	if target.prID == 0 && text.Title == "" {
		writeProblem(w, http.StatusBadRequest, "the Run has no PR yet: the first pr needs a title")
		return
	}
	settings, err := d.store.settings(e.organizationID, e.projectID)
	if errors.Is(err, errNotFound) {
		writeProblem(w, http.StatusConflict, "the Project has no Factory settings")
		return
	}
	if err != nil {
		d.serverError(w, "read the Factory settings", err)
		return
	}
	canRefuse := settings.PRGate == dispatcherapi.PRGateEnforce && target.prID == 0
	missing, err := d.store.recordWouldRefuse(e.runID, e.id, text.HeadCommit, text.Review, canRefuse, d.now().UTC())
	if err != nil {
		d.log.Error("could not record the pr call's would-refuse row", "run", e.runID, "error", err)
		if canRefuse {
			writeProblem(w, http.StatusServiceUnavailable, "the PR gate could not read its facts ("+err.Error()+
				"), so no PR opened. Run the same solidtrace pr call again.")
			return
		}
	}
	if canRefuse && len(missing) > 0 {
		writeProblem(w, http.StatusUnprocessableEntity, refusalText(settings.Project, missing))
		return
	}
	if target.prID != 0 {
		d.moveToPRStage(e)
	}
	if target.repository == "" {
		target.repository = settings.Repository
	}
	f, err := d.connectedForge(e.organizationID, target.repository, settings.Connection)
	if err != nil {
		writeProblem(w, http.StatusConflict, err.Error())
		return
	}
	description := ""
	if text.Description != "" || target.prID == 0 {
		if description, err = d.withBlock(e.runID, text.Description); err != nil {
			d.serverError(w, "read the Run's last report", err)
			return
		}
	}
	if target.prID != 0 {
		got, err := f.UpdatePR(ctx, target.repository, target.prID,
			forge.PRText{Title: text.Title, Description: description})
		if err != nil {
			writeProblem(w, http.StatusBadGateway, err.Error())
			return
		}
		link := got.Link
		if link == "" {
			link = target.prURL
		}
		writeJSON(w, http.StatusOK, dispatcherapi.PR{ID: target.prID, URL: link})
		return
	}
	got, err := f.OpenPR(ctx, target.repository, forge.NewPR{Source: dispatcherapi.RunBranch(e.runID),
		Destination: target.baseBranch, Title: text.Title, Description: description})
	if err != nil {
		writeProblem(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := d.store.savePR(e.runID, e.id, got, d.now()); err != nil {
		d.serverError(w, "record the Run's PR", err)
		return
	}
	d.moveToPRStage(e)
	writeJSON(w, http.StatusOK, dispatcherapi.PR{ID: got.ID, URL: got.Link, Opened: true})
}

// moveToPRStage is only for a Run that has a PR. The stage is a record:
// an error does not fail the pr call.
func (d *Dispatcher) moveToPRStage(e storedExecution) {
	if err := d.store.movePRStage(e.runID, e.id, d.now().UTC()); err != nil {
		d.log.Error("could not record the Run stage pr", "run", e.runID, "error", err)
	}
}

type runLocks struct {
	mu   sync.Mutex
	runs map[string]*runLock
}

type runLock struct {
	sync.Mutex
	users int
}

func (l *runLocks) lock(runID string) (unlock func()) {
	l.mu.Lock()
	if l.runs == nil {
		l.runs = map[string]*runLock{}
	}
	rl := l.runs[runID]
	if rl == nil {
		rl = &runLock{}
		l.runs[runID] = rl
	}
	rl.users++
	l.mu.Unlock()
	rl.Lock()
	return func() {
		rl.Unlock()
		l.mu.Lock()
		if rl.users--; rl.users == 0 {
			delete(l.runs, runID)
		}
		l.mu.Unlock()
	}
}

func checkPRText(t dispatcherapi.PRText) string {
	switch {
	case t.Title == "" && t.Description == "":
		return "give a title or a description"
	case !utf8.ValidString(t.Title) || !utf8.ValidString(t.Description):
		return "a title and a description must be UTF-8 text"
	case strings.ContainsAny(t.Title, "\r\n"):
		return "a PR's title is one line"
	case utf8.RuneCountInString(t.Title) > maxPRTitle:
		return "a PR's title can have at most 255 characters"
	case len(t.Description) > maxReportText:
		return "a PR's description can have at most 64 KiB"
	case t.HeadCommit != "" && !validHeadCommit(t.HeadCommit):
		return "a PR's head commit is 40 to 64 lower case hex digits"
	}
	return ""
}

type prTarget struct {
	repository, baseBranch, prURL string
	prID                          int
}

func (s *store) prTarget(runID string) (prTarget, error) {
	var t prTarget
	err := s.db.QueryRow(`SELECT repository, base_branch, pr_id, pr_url FROM runs WHERE id = ?`, runID).
		Scan(&t.repository, &t.baseBranch, &t.prID, &t.prURL)
	return t, err
}

func (s *store) savePR(runID, executionID string, pr forge.PR, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`UPDATE runs SET pr_id = ?, pr_url = ? WHERE id = ? AND pr_id = 0`, pr.ID, pr.Link, runID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		if err == nil {
			err = sql.ErrNoRows
		}
		return err
	}
	if err := recordEvent(tx, at, runID, eventPROpened, map[string]any{"execution.id": executionID,
		"pr.id": pr.ID}); err != nil {
		return err
	}
	return s.commit(tx)
}
