package dispatcher

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/solidtrace/cli/dispatcherapi"
)

const executionsMetric = "solidtrace_factory_executions"

type executionCount struct {
	machineKind string
	placed      bool
	count       int
}

func (s *store) liveTaskExecutions() ([]executionCount, error) {
	rows, err := s.db.Query(`SELECT COALESCE(json_extract(e.factory_file, '$.machine_kind'), ''),
		e.placed_at IS NOT NULL OR e.state = ?, count(*)
		FROM executions e JOIN runs r ON r.id = e.run_id
		WHERE e.state != ? AND e.factory_file != '' AND r.kind != ? AND NOT (e.state = ? AND e.after_execution != '')
		GROUP BY 1, 2`, dispatcherapi.ExecutionRunning, dispatcherapi.ExecutionEnded, dispatcherapi.RunEnvironment,
		dispatcherapi.ExecutionDispatched)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var counts []executionCount
	for rows.Next() {
		var c executionCount
		if err := rows.Scan(&c.machineKind, &c.placed, &c.count); err != nil {
			return nil, err
		}
		counts = append(counts, c)
	}
	return counts, rows.Err()
}

func (d *Dispatcher) metrics(w http.ResponseWriter, _ *http.Request) {
	counts, err := d.store.liveTaskExecutions()
	if err != nil {
		d.log.Error("could not count the Executions for the metrics", "error", err)
		writeProblem(w, http.StatusInternalServerError, "the Dispatcher could not count its Executions")
		return
	}
	type placedCounts struct{ waiting, placed int }
	byKind := map[string]*placedCounts{}
	for _, name := range d.config.machineKindNames(PurposeAgent) {
		byKind[name] = &placedCounts{}
	}
	for _, c := range counts {
		name := c.machineKind
		if k, ok := d.config.MachineKind(name); ok {
			name = k.Name
		}
		if byKind[name] == nil {
			byKind[name] = &placedCounts{}
		}
		if c.placed {
			byKind[name].placed += c.count
		} else {
			byKind[name].waiting += c.count
		}
	}
	names := make([]string, 0, len(byKind))
	for name := range byKind {
		names = append(names, name)
	}
	slices.Sort(names)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "# HELP %s The Executions of task Runs that the Runner has and that did not end, for each agent "+
		"machine kind. placed is false for an Execution that waits for a VM.\n# TYPE %[1]s gauge\n", executionsMetric)
	for _, name := range names {
		kind := strconv.Quote(name)
		fmt.Fprintf(w, "%s{machine_kind=%s,placed=\"false\"} %d\n", executionsMetric, kind, byKind[name].waiting)
		fmt.Fprintf(w, "%s{machine_kind=%s,placed=\"true\"} %d\n", executionsMetric, kind, byKind[name].placed)
	}
}
