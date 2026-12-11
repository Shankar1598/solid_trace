package dispatcher

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

func metricLines(t *testing.T, w *adminWorld) string {
	t.Helper()
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics: %d %s", rec.Code, rec.Body)
	}
	var lines []string
	for _, l := range strings.Split(rec.Body.String(), "\n") {
		if strings.HasPrefix(l, executionsMetric+"{") {
			lines = append(lines, strings.TrimPrefix(l, executionsMetric))
		}
	}
	return strings.Join(lines, "\n")
}

func TestATakeOverCountsItsRunOnOneVM(t *testing.T) {
	w := newAdminWorld(t)
	w.d.config.MachineKinds = []MachineKind{{Name: "standard", MemoryMB: 12288}}
	s := w.d.store
	startedExecution(t, w)
	file, _ := encodeFactoryFile(factoryFile{MachineKind: "standard"})
	if err := s.setFactoryFile("e-1", file); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE executions SET workload = 'w-1', placed_at = 1 WHERE id = 'e-1'`); err != nil {
		t.Fatal(err)
	}
	oneVM := "{machine_kind=\"standard\",placed=\"false\"} 0\n{machine_kind=\"standard\",placed=\"true\"} 1"

	if _, err := s.takeOver("7", "r-1", ana, "t-1", w.clock(), DefaultTakeOverAttach); err != nil {
		t.Fatal(err)
	}
	if got := metricLines(t, w); got != oneVM {
		t.Errorf("while the headless Execution ends, the metrics are\n%s\nwant one Execution on a VM:\n%s", got, oneVM)
	}

	if err := s.endExecution("e-1", dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndTakenOver}, w.clock()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.startExecution("t-1", w.clock(), defaultLimits, logsStart{}); err != nil {
		t.Fatal(err)
	}
	if got := metricLines(t, w); got != oneVM {
		t.Errorf("when the take-over runs, the metrics are\n%s\nwant one Execution on a VM:\n%s", got, oneVM)
	}
}
