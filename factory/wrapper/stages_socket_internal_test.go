package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/agentsocket"
	"github.com/solidtrace/cli/dispatcherapi"
)

// scriptedDispatcher is a fake Dispatcher that gives the answer of its
// script to each call, and records the call when it has answered.
type scriptedDispatcher struct {
	mu     sync.Mutex
	calls  map[string][][]byte
	answer func(verb string, body []byte) (int, any)
}

func (d *scriptedDispatcher) got(verb string) [][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls[verb]
}

// executionWithScript is an Execution with a fake boundary, a fake
// Dispatcher that answers with answer, and a wrapper folder whose path is
// short enough for the agent's socket.
func executionWithScript(t *testing.T, boundary killBoundary, answer func(verb string, body []byte) (int, any)) (
	*execution, *scriptedDispatcher) {
	t.Helper()
	d := &scriptedDispatcher{calls: map[string][][]byte{}, answer: answer}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		verb := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		status, v := d.answer(verb, body)
		d.mu.Lock()
		d.calls[verb] = append(d.calls[verb], body)
		d.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}))
	t.Cleanup(server.Close)
	dir, err := os.MkdirTemp("", "ws-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	identity := filepath.Join(dir, "identity")
	if err := os.WriteFile(identity, []byte("jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config{dispatcherURL: server.URL, execution: "ex-1", identityFile: identity, docker: "/no/docker",
		dir: dir, home: filepath.Join(dir, "home")}
	return newExecution(context.Background(), cfg, newClient(cfg), dispatcherapi.Task{}, io.Discard, boundary, runUser{}), d
}

// onSocket serves the Execution's agent's socket, and gives a function
// that posts body to a route of it.
func onSocket(t *testing.T, e *execution) func(route, body string) (int, []byte) {
	t.Helper()
	server, err := e.serveSocket(os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	client := agentsocket.Client(e.cfg.socket())
	return func(route, body string) (int, []byte) {
		t.Helper()
		resp, err := client.Post("http://agent-socket"+route, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST %s on the agent's socket: %v", route, err)
		}
		defer resp.Body.Close()
		answer, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, answer
	}
}

func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

func problemOf(body []byte) string {
	var p dispatcherapi.Problem
	_ = json.Unmarshal(body, &p)
	return p.Error
}

// stageRoutes are the three socket routes of the stage calls, each with
// the verb of its Dispatcher call and a body that an agent sends.
var stageRoutes = []struct{ route, verb, body string }{
	{"/stage", "stage", `{"stage":"build"}`},
	{"/ticket", "ticket", `{"ticket":"T2","event":"contract","title":"CLI and wrapper",` +
		`"contract_commits":["9ab1234"],"test_commands":["go test ./..."]}`},
	{"/status", "stages", `{}`},
}

func TestTheSocketSendsEachStageCallToTheDispatcherAndGivesBackItsAnswer(t *testing.T) {
	answers := map[string]any{
		"stage": dispatcherapi.StageAnswer{Change: dispatcherapi.StageChange{Event: "build", From: "pr",
			To: "build", Reason: "the Run stage is pr: it does not move back to build"}, Stage: "pr"},
		"ticket": dispatcherapi.StageAnswer{Applied: true, Change: dispatcherapi.StageChange{Ticket: "T2",
			Event: "contract", From: "contract", To: "contract", Applied: true}, Stage: "build",
			Ticket: &dispatcherapi.BuildTicket{ID: "T2", Title: "CLI and wrapper", Stage: "contract",
				ContractCommits: []string{"9ab1234"}, TestCommands: []string{"go test ./..."}}},
		"stages": dispatcherapi.Stages{Stage: "build", Tickets: []dispatcherapi.BuildTicket{
			{ID: "T1", Title: "Dispatcher", Stage: "done"}, {ID: "T2", Title: "CLI and wrapper", Stage: "build", FailCount: 1}}},
	}
	e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(verb string, _ []byte) (int, any) {
		if a, ok := answers[verb]; ok {
			return http.StatusOK, a
		}
		return http.StatusNotFound, dispatcherapi.Problem{Error: "no such path"}
	})
	post := onSocket(t, e)

	for _, r := range stageRoutes {
		status, body := post(r.route, r.body)

		want, _ := json.Marshal(answers[r.verb])
		if status != http.StatusOK || !sameJSON(t, body, want) {
			t.Errorf("POST %s: %d %s, want 200 and the Dispatcher's answer %s", r.route, status, body, want)
		}
		calls := d.got(r.verb)
		if len(calls) != 1 {
			t.Errorf("POST %s: the Dispatcher got %d %s calls, want 1", r.route, len(calls), r.verb)
			continue
		}
		if r.verb != "stages" && !sameJSON(t, calls[0], []byte(r.body)) {
			t.Errorf("POST %s: the Dispatcher got %s, want the agent's body %s", r.route, calls[0], r.body)
		}
	}
}

func TestTheSocketGivesBackTheDispatchersRefusalOfAStageCall(t *testing.T) {
	const refusal = "a ticket id matches ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$"
	e, _ := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
		return http.StatusBadRequest, dispatcherapi.Problem{Error: refusal}
	})
	post := onSocket(t, e)

	for _, r := range stageRoutes {
		status, body := post(r.route, r.body)

		if status != http.StatusBadRequest || problemOf(body) != refusal {
			t.Errorf("POST %s: %d %s, want 400 with the Dispatcher's message %q", r.route, status, body, refusal)
		}
	}
}

func TestTheDispatchersNotFoundBecomesTheDispatcherDoesNotKnowThisCall(t *testing.T) {
	e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(verb string, _ []byte) (int, any) {
		return http.StatusNotFound, dispatcherapi.Problem{Error: "no such path: /api/v1/executions/ex-1/" + verb}
	})
	post := onSocket(t, e)

	for _, r := range stageRoutes {
		status, body := post(r.route, r.body)

		if status != http.StatusNotFound || !strings.Contains(problemOf(body), "the Dispatcher does not know this call") {
			t.Errorf("POST %s: %d %s, want 404 with \"the Dispatcher does not know this call\"", r.route, status, body)
		}
		if n := len(d.got(r.verb)); n != 1 {
			t.Errorf("POST %s: the Dispatcher got %d %s calls, want 1", r.route, n, r.verb)
		}
	}
}

func TestTheSocketRefusesEachStageCallWhileTheExecutionEnds(t *testing.T) {
	ends := map[string]func(e *execution){
		"ending": func(e *execution) {
			e.mu.Lock()
			e.ending = true
			e.mu.Unlock()
		},
		"marked": func(e *execution) { e.setMarker(dispatcherapi.EndPreempted) },
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
				return http.StatusOK, dispatcherapi.StageAnswer{Applied: true}
			})
			post := onSocket(t, e)
			end(e)

			for _, r := range stageRoutes {
				status, body := post(r.route, r.body)

				if status != http.StatusConflict {
					t.Errorf("POST %s while %s: %d %s, want 409", r.route, name, status, body)
				}
				if n := len(d.got(r.verb)); n != 0 {
					t.Errorf("POST %s while %s: the Dispatcher got %d %s calls, want none", r.route, name, n, r.verb)
				}
			}
		})
	}
}

// gitWorkDir makes a git repository with one commit, and gives its folder
// and the commit.
func gitWorkDir(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, "init", "-q", "-b", "main", dir)
	gitRun(t, "-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty",
		"-m", "Start")
	return dir, gitRun(t, "-C", dir, "rev-parse", "HEAD")
}

func checkOf(t *testing.T, route string, status int, body []byte) dispatcherapi.CheckResult {
	t.Helper()
	var answer dispatcherapi.CheckAnswer
	if status != http.StatusOK || json.Unmarshal(body, &answer) != nil || len(answer.Checks) != 1 {
		t.Fatalf("POST %s: %d %s, want 200 with one check", route, status, body)
	}
	return answer.Checks[0]
}

func TestACheckHasTheHeadCommitAndTheCleanFlagOfItsWorkTreeWhenItStarts(t *testing.T) {
	e, d := executionWithScript(t, &startingBoundary{fakeBoundary{emptyAfter: 1}}, func(string, []byte) (int, any) {
		return http.StatusOK, struct{}{}
	})
	var first string
	e.workDir, first = gitWorkDir(t)
	post := onSocket(t, e)

	steps := []struct {
		command string
		head    func() string
		clean   bool
	}{
		// The tree is clean when the check starts; the check adds an untracked file.
		{"echo checked && touch made-by-the-check", func() string { return first }, true},
		// The untracked file is there when the check starts; the check commits it.
		{"git add -A && git -c user.name=T -c user.email=t@example.invalid commit -q -m Next",
			func() string { return first }, false},
		// The commit of the check before is the head, and the tree is clean.
		{"true", func() string { return gitRun(t, "-C", e.workDir, "rev-parse", "HEAD") }, true},
	}
	for i, s := range steps {
		body, _ := json.Marshal(dispatcherapi.CheckRun{Command: s.command})
		status, answer := post("/check", string(body))

		got := checkOf(t, "/check", status, answer)
		if !got.Passed {
			t.Fatalf("check %d (%s) failed: %s", i+1, s.command, got.Output)
		}
		if i == 0 && !strings.Contains(got.Output, "checked") {
			t.Errorf("the agent got the first check with the output %q, want \"checked\"", got.Output)
		}
		if want := s.head(); got.HeadCommit != want || got.Clean != s.clean {
			t.Errorf("check %d (%s): head_commit %q, clean %v; want %q, %v", i+1, s.command, got.HeadCommit, got.Clean,
				want, s.clean)
		}
		sent := d.got("checks")
		if len(sent) != i+1 {
			t.Fatalf("after check %d, the Dispatcher got %d checks calls, want %d", i+1, len(sent), i+1)
		}
		var record dispatcherapi.CheckResult
		if err := json.Unmarshal(sent[i], &record); err != nil {
			t.Fatalf("the checks call %s: %v", sent[i], err)
		}
		if record.Command != s.command || record.HeadCommit != got.HeadCommit || record.Clean != got.Clean ||
			!record.Passed || record.Output != "" {
			t.Errorf("check %d: the Dispatcher got %+v, want the check with head_commit %q, clean %v and no output",
				i+1, record, got.HeadCommit, got.Clean)
		}
	}
}

func TestTheChecksCallReachesTheDispatcherBeforeTheCheckAnswers(t *testing.T) {
	const answerAfter = 300 * time.Millisecond
	e, d := executionWithScript(t, &startingBoundary{fakeBoundary{emptyAfter: 1}}, func(verb string, _ []byte) (int, any) {
		if verb == "checks" {
			time.Sleep(answerAfter)
		}
		return http.StatusOK, struct{}{}
	})
	e.workDir, _ = gitWorkDir(t)
	post := onSocket(t, e)

	status, answer := post("/check", `{"command":"true"}`)

	checkOf(t, "/check", status, answer)
	if n := len(d.got("checks")); n != 1 {
		t.Errorf("when the check answered, the Dispatcher had answered %d checks calls, want 1", n)
	}
}

func TestACheckAnswersAsBeforeWhenTheDispatcherDoesNotKnowTheChecksCall(t *testing.T) {
	e, d := executionWithScript(t, &startingBoundary{fakeBoundary{emptyAfter: 1}}, func(verb string, _ []byte) (int, any) {
		return http.StatusNotFound, dispatcherapi.Problem{Error: "no such path: /api/v1/executions/ex-1/" + verb}
	})
	e.workDir, _ = gitWorkDir(t)
	post := onSocket(t, e)

	cases := []struct {
		command string
		passed  bool
		exit    int
	}{{"true", true, 0}, {"exit 3", false, 3}}
	for i, c := range cases {
		status, answer := post("/check", `{"command":"`+c.command+`"}`)

		got := checkOf(t, "/check", status, answer)
		if got.Passed != c.passed || got.ExitStatus != c.exit || got.Command != c.command {
			t.Errorf("the check %q with a 404 to its checks call: %+v, want passed %v, exit status %d", c.command, got,
				c.passed, c.exit)
		}
		if n := len(d.got("checks")); n != i+1 {
			t.Errorf("after the check %q, the Dispatcher got %d checks calls, want %d", c.command, n, i+1)
		}
	}
}

// prCheckout makes a forge and a checkout whose Run branch has one commit,
// and gives the commit.
func prCheckout(t *testing.T, e *execution) string {
	t.Helper()
	root := t.TempDir()
	forge := filepath.Join(root, "forge.git")
	e.checkout = filepath.Join(root, "checkout")
	e.task.Branch, e.task.CloneURL = "agent/run-1", forge
	gitRun(t, "init", "-q", "--bare", forge)
	gitRun(t, "init", "-q", "-b", e.task.Branch, e.checkout)
	gitRun(t, "-C", e.checkout, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-q",
		"--allow-empty", "-m", "Fix the cart")
	return gitRun(t, "-C", e.checkout, "rev-parse", "HEAD")
}

var openedPR = dispatcherapi.PR{ID: 7, URL: "https://forge.example/shop/pull/7", Opened: true}

func prBodies(t *testing.T, d *scriptedDispatcher) []dispatcherapi.PRText {
	t.Helper()
	var texts []dispatcherapi.PRText
	for _, b := range d.got("pr") {
		var text dispatcherapi.PRText
		if err := json.Unmarshal(b, &text); err != nil {
			t.Fatalf("the pr call %s: %v", b, err)
		}
		texts = append(texts, text)
	}
	return texts
}

func TestThePRCallHasThePushedTipAsItsHeadCommit(t *testing.T) {
	e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(string, []byte) (int, any) {
		return http.StatusOK, openedPR
	})
	tip := prCheckout(t, e)
	post := onSocket(t, e)

	status, body := post("/pr", `{"title":"Fix the cart","description":"Fixed","head_commit":"`+
		strings.Repeat("a", 40)+`"}`)

	var pr dispatcherapi.PR
	if status != http.StatusOK || json.Unmarshal(body, &pr) != nil || pr != openedPR {
		t.Fatalf("the pr call: %d %s, want 200 with %+v", status, body, openedPR)
	}
	want := []dispatcherapi.PRText{{Title: "Fix the cart", Description: "Fixed", HeadCommit: tip}}
	if got := prBodies(t, d); !reflect.DeepEqual(got, want) {
		t.Errorf("the Dispatcher got the pr calls %+v, want %+v", got, want)
	}
	if pushed := gitRun(t, "-C", e.task.CloneURL, "rev-parse", "refs/heads/"+e.task.Branch); pushed != tip {
		t.Errorf("the forge has %s on the Run's branch, want the tip %s", pushed, tip)
	}
}

func TestAPRCallThatAnOlderDispatcherRefusesForItsHeadCommitGoesAgainWithoutIt(t *testing.T) {
	e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(_ string, body []byte) (int, any) {
		if bytes.Contains(body, []byte(`"head_commit"`)) {
			return http.StatusBadRequest, dispatcherapi.Problem{Error: "the body must be a JSON object with title and description"}
		}
		return http.StatusOK, openedPR
	})
	tip := prCheckout(t, e)
	post := onSocket(t, e)

	status, body := post("/pr", `{"title":"Fix the cart","description":"Fixed"}`)

	var pr dispatcherapi.PR
	if status != http.StatusOK || json.Unmarshal(body, &pr) != nil || pr != openedPR {
		t.Errorf("the pr call: %d %s, want 200 with %+v", status, body, openedPR)
	}
	want := []dispatcherapi.PRText{
		{Title: "Fix the cart", Description: "Fixed", HeadCommit: tip},
		{Title: "Fix the cart", Description: "Fixed"},
	}
	if got := prBodies(t, d); !reflect.DeepEqual(got, want) {
		t.Errorf("the Dispatcher got the pr calls %+v, want %+v", got, want)
	}
}
