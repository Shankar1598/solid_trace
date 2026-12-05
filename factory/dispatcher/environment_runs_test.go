package dispatcher_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/internal/factorytest"
)

// Dev environments: Runs of the kind environment on environment machine
// kinds.

// environmentKinds are two agent kinds and two environment kinds, of the
// maximums 2 and 1.
var environmentKinds = []dispatcher.MachineKind{
	{Name: "standard", MemoryMB: 12288},
	{Name: "large", MemoryMB: 28672},
	{Name: "dev-us-east1", MemoryMB: 30000, Purpose: dispatcher.PurposeEnvironment, Max: 2},
	{Name: "dev-us-west1", MemoryMB: 30000, Purpose: dispatcher.PurposeEnvironment, Max: 1},
}

// environmentEnv is a factory test environment with environmentKinds and
// the Project shop. With a runner, the Project has a repository on the
// fake Forge. The commands of the environments' VMs do nothing, unless
// an option of the test sets others.
func environmentEnv(t *testing.T, options ...factorytest.Option) *factorytest.Env {
	t.Helper()
	options = append([]factorytest.Option{func(e *factorytest.Env) {
		e.Config.MachineKinds = environmentKinds
		e.Config.EnvironmentCreate, e.Config.EnvironmentDelete, e.Config.EnvironmentDiskDelete = "true", "true", "true"
	}}, options...)
	env := factorytest.New(t, options...)
	env.Project("shop")
	return env
}

// developer is a member with their Personal Bitbucket token, which a dev
// environment needs.
func developer(env *factorytest.Env, name string) *factorytest.Person {
	p := env.Member(name)
	p.SetForgeToken()
	return p
}

// startEnvironment starts a dev environment on kind.
func startEnvironment(p *factorytest.Person, kind string) factorytest.Answer {
	return p.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "kind": "environment", "machine_kind": kind})
}

func TestADevEnvironmentStartsInATakeOverOnItsEnvironmentKind(t *testing.T) {
	env := environmentEnv(t)
	ana := developer(env, "Ana")

	a := ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "kind": "environment",
		"machine_kind": "dev-us-east1", "branch": "feature/cart"})
	if a.Status != http.StatusCreated {
		t.Fatalf("the start: %d %s", a.Status, a.Body)
	}
	var run dispatcherapi.Run
	a.JSON(t, &run)
	got := ana.API("GET", "/api/v1/runs/"+run.ID, nil)
	got.JSON(t, &run)
	if run.Kind != dispatcherapi.RunEnvironment || run.MachineKind != "dev-us-east1" || run.Prompt != "" ||
		run.State != dispatcherapi.StateQueued || run.Reason != "queued to start in a terminal for ana@example.com" ||
		run.Title != "Dev environment on dev-us-east1 from feature/cart" || run.BaseBranch != "feature/cart" {
		t.Errorf("the Run is %+v", run)
	}
	first := run.ID
	// Each run event has the kind, the machine kind and the VM, for the
	// Runs page and the Run page.
	for i, ev := range env.WaitForRunEvents(first, 3) {
		if ev["run.kind"] != "environment" || ev["run.machine_kind"] != "dev-us-east1" ||
			ev["run.vm"] != "env-"+strings.ToLower(first) {
			t.Errorf("run event %d (%v): kind %v, machine kind %v, VM %v", i+1, ev["event.kind"], ev["run.kind"],
				ev["run.machine_kind"], ev["run.vm"])
		}
	}

	// With no branch, a dev environment starts from the Project's default
	// branch.
	if a := env.Admin().API("PUT", "/api/v1/projects/shop/settings", map[string]string{
		"repository": "bitbucket.org/example/shop", "base_branch": "develop"}); a.Status != http.StatusOK {
		t.Fatalf("save the default branch: %d %s", a.Status, a.Body)
	}
	env.Clock.Advance(time.Minute)
	a = startEnvironment(ana, "dev-us-east1")
	a.JSON(t, &run)
	if a.Status != http.StatusCreated || run.Title != "Dev environment on dev-us-east1 from develop" {
		t.Errorf("the start with no branch: %d %s, want the title from develop", a.Status, a.Body)
	}
	// solidtrace env list shows the branch that each dev environment
	// started from, newest first.
	list := ana.CLI("env", "list", "--dispatcher", env.URL())
	if want := "environments[2]{id,kind,branch,state,attach}:\n  " + run.ID + ",dev-us-east1,develop,queued,\"\"\n  " +
		first + ",dev-us-east1,feature/cart,queued,\"\"\n"; list.Code != 0 || !strings.Contains(list.Stdout, want) {
		t.Errorf("solidtrace env list: exit %d\n%s%s\nwant %s", list.Code, list.Stdout, list.Stderr, want)
	}
	// The list has no kept disk: its help says where they are.
	if !strings.Contains(list.Stdout, "the MCP tool get_run show it") {
		t.Errorf("solidtrace env list does not say where the kept disks are:\n%s", list.Stdout)
	}

	// A task Run has the kind task and no machine kind.
	a = ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "prompt": "Fix the cart"})
	var task dispatcherapi.Run
	a.JSON(t, &task)
	ana.API("GET", "/api/v1/runs/"+task.ID, nil).JSON(t, &task)
	if a.Status != http.StatusCreated || task.Kind != dispatcherapi.RunTask || task.MachineKind != "" {
		t.Errorf("the task Run: %d %+v", a.Status, task)
	}
}

// A person's list of dev environments has only the dev environments that
// the person started and that are not ended: not another person's, not
// a task Run, and not a stopped one. An admin sees only the admin's own.
func TestTheListOfDevEnvironmentsHasOnlyThePersonsOwn(t *testing.T) {
	env := environmentEnv(t)
	ana, ben := developer(env, "Ana"), developer(env, "Ben")
	var anas, bens, stopped dispatcherapi.Run
	startEnvironment(ana, "dev-us-east1").JSON(t, &anas)
	startEnvironment(ben, "dev-us-east1").JSON(t, &bens)
	startEnvironment(ana, "dev-us-west1").JSON(t, &stopped)
	if a := ana.API("POST", "/api/v1/runs/"+stopped.ID+"/stop", nil); a.Status != http.StatusOK {
		t.Fatalf("the stop: %d %s", a.Status, a.Body)
	}
	if a := ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "prompt": "Fix the cart"}); a.Status !=
		http.StatusCreated {
		t.Fatalf("the task Run: %d %s", a.Status, a.Body)
	}
	for _, c := range []struct {
		name string
		p    *factorytest.Person
		want []string
	}{{"Ana", ana, []string{anas.ID}}, {"Ben", ben, []string{bens.ID}}, {"the admin", env.Admin(), nil}} {
		a := c.p.API("GET", "/api/v1/environments", nil)
		var list dispatcherapi.Runs
		a.JSON(t, &list)
		var ids []string
		for _, r := range list.Runs {
			ids = append(ids, r.ID)
		}
		if a.Status != http.StatusOK || !slices.Equal(ids, c.want) {
			t.Errorf("%s's dev environments: %d %v, want %v", c.name, a.Status, ids, c.want)
		}
	}
}

// An operator with no environment machine kind has no dev environments:
// a start is refused with the reason.
func TestADevEnvironmentNeedsAnEnvironmentKindOfTheOperator(t *testing.T) {
	env := factorytest.New(t, func(e *factorytest.Env) { e.Config.MachineKinds = environmentKinds[:2] })
	env.Project("shop")
	a := startEnvironment(developer(env, "Ana"), "dev-us-east1")
	const want = "the operator has no environment machine kind: this Dispatcher starts no dev environment"
	if a.Status != http.StatusBadRequest || !strings.Contains(string(a.Body), want) {
		t.Errorf("the start: %d %s, want 400 with %q", a.Status, a.Body, want)
	}
}

func TestAStartIsRefusedWithTheReason(t *testing.T) {
	env := environmentEnv(t)
	ana := developer(env, "Ana")
	for _, c := range []struct {
		name string
		body map[string]any
		want string
	}{
		{"an environment with a prompt", map[string]any{"kind": "environment", "machine_kind": "dev-us-east1",
			"prompt": "Fix the cart"}, "a dev environment takes no prompt"},
		{"an environment with no machine kind", map[string]any{"kind": "environment"},
			`a dev environment needs machine_kind, an environment machine kind of the operator ` +
				`(dev-us-east1, dev-us-west1) or the region at the end of one name, not ""`},
		{"an environment on an agent kind", map[string]any{"kind": "environment", "machine_kind": "standard"},
			`a dev environment needs machine_kind, an environment machine kind of the operator ` +
				`(dev-us-east1, dev-us-west1) or the region at the end of one name, not "standard"`},
		{"an environment on a kind that the operator has not", map[string]any{"kind": "environment",
			"machine_kind": "dev-mars"}, `not "dev-mars"`},
		{"a task Run with a machine kind", map[string]any{"prompt": "Fix the cart", "machine_kind": "dev-us-east1"},
			"a task Run takes no machine_kind: its factory file names its machine kind"},
		{"a task Run that is fresh", map[string]any{"prompt": "Fix the cart", "fresh": true},
			"a task Run takes no fresh: only a dev environment restores an earlier save"},
		{"a task Run with no prompt", map[string]any{"kind": "task"}, "a Run needs a prompt"},
		{"another kind", map[string]any{"kind": "sandbox", "prompt": "Fix the cart"},
			`the kind must be task or environment, not "sandbox"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.body["project"] = "shop"
			a := ana.API("POST", "/api/v1/runs", c.body)
			var problem dispatcherapi.Problem
			a.JSON(t, &problem)
			if a.Status != http.StatusBadRequest || !strings.Contains(problem.Error, c.want) {
				t.Errorf("%d %s, want 400 with %q", a.Status, a.Body, c.want)
			}
		})
	}
	var runs dispatcherapi.Runs
	ana.API("GET", "/api/v1/runs", nil).JSON(t, &runs)
	if len(runs.Runs) != 0 {
		t.Errorf("the refused starts made %d Runs", len(runs.Runs))
	}
}

// A person can give a region in place of the environment kind: the one
// environment kind whose name ends with -<region>. A region at the end of
// two kinds' names selects none.
func TestARegionSelectsTheOneEnvironmentKindWhoseNameEndsWithIt(t *testing.T) {
	env := environmentEnv(t, func(e *factorytest.Env) {
		e.Config.MachineKinds = append(append([]dispatcher.MachineKind{}, environmentKinds...),
			dispatcher.MachineKind{Name: "gpu-us-west1", MemoryMB: 30000, Purpose: dispatcher.PurposeEnvironment, Max: 1})
	})
	ana := developer(env, "Ana")
	var run dispatcherapi.Run
	a := startEnvironment(ana, "us-east1")
	a.JSON(t, &run)
	if a.Status != http.StatusCreated || run.MachineKind != "dev-us-east1" {
		t.Errorf("the start in us-east1: %d %s, want a dev environment on dev-us-east1", a.Status, a.Body)
	}
	for _, region := range []string{"us-west1", "east1-x", "dev"} {
		if a := startEnvironment(ana, region); a.Status != http.StatusBadRequest ||
			!strings.Contains(string(a.Body), "or the region at the end of one name") {
			t.Errorf("the start in %s: %d %s, want 400", region, a.Status, a.Body)
		}
	}
}

// Starts at the same time on a kind of maximum 2: two get their
// environment, and each other one is refused with the count. A stop
// frees a place when its VM is deleted. The maximum of each kind is its
// own.
func TestTheMaximumOfAnEnvironmentKindHoldsForStartsAtTheSameTime(t *testing.T) {
	// With a Runner, the VM loop deletes the VM of a stopped environment.
	env := environmentEnv(t, factorytest.WithRunner(&kindRunner{kinds: map[string]string{}, nodes: map[string]string{}}))
	ana := developer(env, "Ana")

	const starts = 6
	answers := make([]factorytest.Answer, starts)
	var wg sync.WaitGroup
	for i := range starts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = startEnvironment(ana, "dev-us-east1")
		}()
	}
	wg.Wait()
	var created []string
	for _, a := range answers {
		switch a.Status {
		case http.StatusCreated:
			var run dispatcherapi.Run
			a.JSON(t, &run)
			created = append(created, run.ID)
		case http.StatusConflict:
			const full = "dev-us-east1 is full (2 of 2): stop one of your environments, or select another region"
			if !strings.Contains(string(a.Body), full) {
				t.Errorf("a refusal says %s, want %q", a.Body, full)
			}
		default:
			t.Errorf("a start: %d %s", a.Status, a.Body)
		}
	}
	if len(created) != 2 {
		t.Fatalf("%d starts made an environment, want 2", len(created))
	}

	if a := startEnvironment(ana, "dev-us-west1"); a.Status != http.StatusCreated {
		t.Errorf("the other kind: %d %s, want 201", a.Status, a.Body)
	}
	if a := startEnvironment(ana, "dev-us-west1"); a.Status != http.StatusConflict ||
		!strings.Contains(string(a.Body), "dev-us-west1 is full (1 of 1)") {
		t.Errorf("the other kind at its maximum: %d %s, want 409", a.Status, a.Body)
	}
	// A task Run does not count.
	if a := ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "prompt": "Fix the cart"}); a.Status != http.StatusCreated {
		t.Errorf("a task Run: %d %s", a.Status, a.Body)
	}

	if a := ana.API("POST", "/api/v1/runs/"+created[0]+"/stop", nil); a.Status != http.StatusOK {
		t.Fatalf("the stop: %d %s", a.Status, a.Body)
	}
	// The place is free when the stopped dev environment's VM is deleted.
	waitFor(t, "a start after a stop and the delete of its VM", func() bool {
		return startEnvironment(ana, "dev-us-east1").Status == http.StatusCreated
	})
}

// The maximum of a pool counts the VMs that are not deleted. A stopped
// dev environment whose VM delete fails (and is tried again each minute)
// keeps its VM, so the next start on a pool of Max 1 is refused, and no
// second VM is made.
func TestThePoolMaximumCountsTheVMsThatAreNotDeleted(t *testing.T) {
	runner := &kindRunner{kinds: map[string]string{}, nodes: map[string]string{}}
	log := filepath.Join(t.TempDir(), "log")
	env := environmentEnv(t, factorytest.WithRunner(runner), func(e *factorytest.Env) {
		e.Config.EnvironmentCreate = "echo create {vm} >>" + log
		e.Config.EnvironmentDelete = "echo delete-failed {vm} >>" + log + "; false"
	})
	ana := developer(env, "Ana")
	ben := developer(env, "Ben")
	written := func() string { data, _ := os.ReadFile(log); return string(data) }

	var first dispatcherapi.Run
	startEnvironment(ana, "dev-us-west1").JSON(t, &first)
	waitFor(t, "the create of the first VM", func() bool { return strings.Contains(written(), "create env-"+first.ID) })
	if a := ana.API("POST", "/api/v1/runs/"+first.ID+"/stop", nil); a.Status != http.StatusOK {
		t.Fatalf("the stop: %d %s", a.Status, a.Body)
	}
	waitFor(t, "the failed delete of the first VM", func() bool {
		return strings.Contains(written(), "delete-failed env-"+first.ID)
	})

	a := startEnvironment(ben, "dev-us-west1")
	if a.Status != http.StatusConflict || !strings.Contains(string(a.Body), "dev-us-west1 is full (1 of 1)") {
		t.Errorf("a start while the VM of a stopped dev environment is not deleted: %d %s, want 409 \"is full\"",
			a.Status, a.Body)
	}
	if n := strings.Count(written(), "create "); n != 1 {
		t.Errorf("%d creates, want 1:\n%s", n, written())
	}
}

// Each action of an agent is refused on a dev environment, with the
// reason. A stop ends it.
func TestADevEnvironmentRefusesEachActionOfAnAgent(t *testing.T) {
	env := environmentEnv(t)
	ana := developer(env, "Ana")
	var run dispatcherapi.Run
	startEnvironment(ana, "dev-us-east1").JSON(t, &run)

	for _, c := range []struct {
		verb string
		body any
		want string
	}{
		{"messages", map[string]string{"text": "Run the tests"}, "it has no agent to take a message; type in its shell"},
		{"hand-back", nil, "it has no agent to hand it back to; stop it to end it"},
		{"interrupt", nil, "it has no agent to interrupt; stop it to end it"},
		{"take-over", nil, "the person who started it has it from its start"},
	} {
		a := ana.API("POST", "/api/v1/runs/"+run.ID+"/"+c.verb, c.body)
		if a.Status != http.StatusConflict || !strings.Contains(string(a.Body), "the Run is a dev environment: "+c.want) {
			t.Errorf("%s: %d %s, want 409 with %q", c.verb, a.Status, a.Body, c.want)
		}
	}

	a := ana.API("POST", "/api/v1/runs/"+run.ID+"/stop", nil)
	a.JSON(t, &run)
	if a.Status != http.StatusOK || run.State != dispatcherapi.StateStopped {
		t.Errorf("the stop: %d %s", a.Status, a.Body)
	}
	if a := ana.API("POST", "/api/v1/runs/"+run.ID+"/messages", map[string]string{"text": "Continue"}); a.Status != http.StatusConflict {
		t.Errorf("a message after the stop: %d %s, want 409: a dev environment is never queued again", a.Status, a.Body)
	}
}

// kindRunner is a Runner that keeps the machine kind and the node of
// each dispatch, and starts nothing.
type kindRunner struct {
	mu    sync.Mutex
	kinds map[string]string
	nodes map[string]string
}

func (r *kindRunner) Dispatch(_ context.Context, e dispatcher.RunnerExecution) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.kinds[e.Run] = e.MachineKind
	if r.nodes != nil {
		r.nodes[e.Run] = e.Node
	}
	return "workload-" + e.Execution, nil
}

func (r *kindRunner) kind(run string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	kind, ok := r.kinds[run]
	return kind, ok
}

func (r *kindRunner) node(run string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.nodes[run]
}

func (r *kindRunner) Workload(context.Context, dispatcher.Identity) (string, error) {
	return "", dispatcher.ErrUnknownWorkload
}

func (r *kindRunner) Events(ctx context.Context, _ int) ([]dispatcher.RunnerEvent, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (r *kindRunner) Stop(context.Context, string) error { return nil }
func (r *kindRunner) JWKSURL() string                    { return "http://127.0.0.1:1/jwks" }

// waitFor waits up to 10 seconds for done.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s after 10 seconds", what)
		}
	}
}

// A dev environment's Execution goes to the kind that the person
// selected, not to the factory file's kind. A factory file that names an
// environment kind fails a task Run with the reason.
func TestADevEnvironmentDispatchesToItsSelectedKind(t *testing.T) {
	runner := &kindRunner{kinds: map[string]string{}}
	env := environmentEnv(t, factorytest.WithRunner(runner))
	ana := developer(env, "Ana")
	env.Forge.Push("example/shop", "main", map[string]string{".solidtrace/factory.toml": `machine_kind = "large"`},
		"A bigger machine")

	var task, environment dispatcherapi.Run
	ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "prompt": "Fix the cart"}).JSON(t, &task)
	startEnvironment(ana, "dev-us-west1").JSON(t, &environment)
	waitFor(t, "dispatch of both Runs", func() bool {
		_, a := runner.kind(task.ID)
		_, b := runner.kind(environment.ID)
		return a && b
	})
	if kind, _ := runner.kind(task.ID); kind != "large" {
		t.Errorf("the task Run went to %q, want large, of its factory file", kind)
	}
	if kind, _ := runner.kind(environment.ID); kind != "dev-us-west1" {
		t.Errorf("the dev environment went to %q, want dev-us-west1, which the person selected", kind)
	}
	var got dispatcherapi.Run
	ana.API("GET", "/api/v1/runs/"+environment.ID, nil).JSON(t, &got)
	if len(got.Executions) != 1 || got.Executions[0].Form != dispatcherapi.FormInteractive ||
		got.Executions[0].TakenOverBy == nil || got.Executions[0].TakenOverBy.Name != "ana@example.com" {
		t.Errorf("the Executions are %+v, want one take-over by Ana", got.Executions)
	}

	env.Forge.Push("example/shop", "main", map[string]string{".solidtrace/factory.toml": `machine_kind = "dev-us-east1"`},
		"A dev machine")
	ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "prompt": "Fix the cart again"}).JSON(t, &task)
	waitFor(t, "the end of the task Run", func() bool {
		ana.API("GET", "/api/v1/runs/"+task.ID, nil).JSON(t, &got)
		return got.State != dispatcherapi.StateQueued
	})
	if _, dispatched := runner.kind(task.ID); dispatched || got.State != dispatcherapi.StateFailed ||
		!strings.Contains(got.Reason, `machine_kind "dev-us-east1" is an environment kind`) {
		t.Errorf("the task Run is %s (%q), dispatched %v; want failed with the reason", got.State, got.Reason, dispatched)
	}
}

// A dev environment gets its own VM when a person starts it: the create
// command runs with the VM's name, and its Execution goes only to the
// node of that name. A task Run goes to any node of its kind. The stop
// deletes the VM, and a second start gets a second VM.
func TestADevEnvironmentGetsItsOwnVMAndItsExecutionGoesToIt(t *testing.T) {
	runner := &kindRunner{kinds: map[string]string{}, nodes: map[string]string{}}
	log := filepath.Join(t.TempDir(), "log")
	env := environmentEnv(t, factorytest.WithRunner(runner), func(e *factorytest.Env) {
		e.Config.EnvironmentCreate = "echo create {vm} {kind} >>" + log
		e.Config.EnvironmentDelete = "echo delete {vm} {kind} >>" + log
	})
	ana := developer(env, "Ana")
	written := func() string { data, _ := os.ReadFile(log); return string(data) }

	var first, second, task dispatcherapi.Run
	startEnvironment(ana, "dev-us-east1").JSON(t, &first)
	vm := "env-" + first.ID
	waitFor(t, "the create of the first VM", func() bool { return written() == "create "+vm+" dev-us-east1\n" })
	waitFor(t, "the dispatch of the first dev environment", func() bool { return runner.node(first.ID) != "" })
	if got := runner.node(first.ID); got != vm {
		t.Errorf("the dev environment's Execution goes to the node %q, want %q", got, vm)
	}
	ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "prompt": "Fix the cart"}).JSON(t, &task)
	waitFor(t, "the dispatch of the task Run", func() bool { _, ok := runner.kind(task.ID); return ok })
	if got := runner.node(task.ID); got != "" {
		t.Errorf("the task Run's Execution goes to the node %q, want any node of its kind", got)
	}

	// The Execution's wrapper has not taken its task: the stop ends it at
	// once, and the VM goes.
	if a := ana.API("POST", "/api/v1/runs/"+first.ID+"/stop", nil); a.Status != http.StatusOK {
		t.Fatalf("the stop: %d %s", a.Status, a.Body)
	}
	waitFor(t, "the delete of the first VM", func() bool {
		return strings.HasSuffix(written(), "delete "+vm+" dev-us-east1\n")
	})
	startEnvironment(ana, "dev-us-east1").JSON(t, &second)
	waitFor(t, "the create of the second VM", func() bool {
		return strings.HasSuffix(written(), "create env-"+second.ID+" dev-us-east1\n")
	})
	if second.ID == first.ID {
		t.Error("the second dev environment has the first one's Run")
	}
}
