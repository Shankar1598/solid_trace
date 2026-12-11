package dispatcher_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/internal/factorytest"
)

func executionMetrics(t *testing.T, env *factorytest.Env) map[string]string {
	t.Helper()
	resp, err := http.Get(env.URL() + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("GET /metrics: %d %s\n%s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	series := map[string]string{}
	for _, line := range strings.Split(string(body), "\n") {
		name, value, ok := strings.Cut(line, " ")
		if ok && strings.HasPrefix(name, "solidtrace_factory_executions{") {
			series[strings.TrimPrefix(name, "solidtrace_factory_executions")] = value
		}
	}
	return series
}

func runExecution(t *testing.T, p *factorytest.Person, runID string) string {
	t.Helper()
	var run dispatcherapi.Run
	waitFor(t, "an Execution of "+runID, func() bool {
		p.API("GET", "/api/v1/runs/"+runID, nil).JSON(t, &run)
		return len(run.Executions) == 1
	})
	return run.Executions[0].ID
}

func TestTheMetricsCountTheExecutionsOfTaskRunsThatNeedAVMForEachAgentKind(t *testing.T) {
	runner := &noVMRunner{}
	env := environmentEnv(t, factorytest.WithRunner(runner))
	env.Project("checkout")
	env.Forge.Push("example/shop", "main", map[string]string{".solidtrace/factory.toml": `machine_kind = "large"`},
		"A bigger machine")
	ana := developer(env, "Ana")

	var large, standard, environment dispatcherapi.Run
	ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "prompt": "Fix the cart"}).JSON(t, &large)
	ana.API("POST", "/api/v1/runs", map[string]any{"project": "checkout", "prompt": "Fix the total"}).JSON(t, &standard)
	startEnvironment(ana, "dev-us-west1").JSON(t, &environment)
	largeExecution := runExecution(t, ana, large.ID)
	runExecution(t, ana, standard.ID)
	runExecution(t, ana, environment.ID)

	want := map[string]string{
		`{machine_kind="large",placed="false"}`:    "1",
		`{machine_kind="large",placed="true"}`:     "0",
		`{machine_kind="standard",placed="false"}`: "1",
		`{machine_kind="standard",placed="true"}`:  "0",
	}
	waitFor(t, "two waiting Executions in the metrics", func() bool {
		return equalSeries(executionMetrics(t, env), want)
	})

	runner.place(largeExecution)
	want[`{machine_kind="large",placed="false"}`], want[`{machine_kind="large",placed="true"}`] = "0", "1"
	waitFor(t, "the placed Execution in the metrics", func() bool {
		return equalSeries(executionMetrics(t, env), want)
	})

	runner.mu.Lock()
	runner.events = append(runner.events, dispatcher.RunnerEvent{Execution: largeExecution,
		State: dispatcher.RunnerFailed, Ended: true, ExitCode: 1})
	runner.mu.Unlock()
	want[`{machine_kind="large",placed="true"}`] = "0"
	waitFor(t, "no large Execution in the metrics after its end", func() bool {
		return equalSeries(executionMetrics(t, env), want)
	})
}

func TestAWaitingExecutionStaysInTheCountOfTheKindThatItWasDispatchedTo(t *testing.T) {
	runner := &noVMRunner{}
	env := environmentEnv(t, factorytest.WithRunner(runner), func(e *factorytest.Env) {
		e.Config.DefaultMachineKind = "standard"
	})
	ana := developer(env, "Ana")
	var run dispatcherapi.Run
	ana.API("POST", "/api/v1/runs", map[string]any{"project": "shop", "prompt": "Fix the cart"}).JSON(t, &run)
	runExecution(t, ana, run.ID)
	want := map[string]string{
		`{machine_kind="large",placed="false"}`:    "0",
		`{machine_kind="large",placed="true"}`:     "0",
		`{machine_kind="standard",placed="false"}`: "1",
		`{machine_kind="standard",placed="true"}`:  "0",
	}
	waitFor(t, "the waiting Execution in the standard count", func() bool {
		return equalSeries(executionMetrics(t, env), want)
	})

	env.Config.DefaultMachineKind = "large"
	env.Restart()

	if got := executionMetrics(t, env); !equalSeries(got, want) {
		t.Errorf("after the default kind changed to large, the metrics are %v, want %v: the Execution's job "+
			"still waits in the standard pool", got, want)
	}
}

func equalSeries(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}
