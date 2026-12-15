package dispatcher

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func (d *Dispatcher) pluginsEvent(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var ev dispatcherapi.PluginsEvent
	if !decode(w, r, &ev, "the body must be a JSON object with loaded, failed and at") {
		return
	}
	details := map[string]any{"execution.id": e.id, "plugins.wrapper_time": ev.At.UTC().Format(time.RFC3339Nano),
		"plugins.loaded": strings.Join(ev.Loaded, ", ")}
	if len(ev.Failed) > 0 {
		failed := make([]string, len(ev.Failed))
		for i, f := range ev.Failed {
			failed[i] = f.Reason
			if f.Plugin != dispatcherapi.AllPlugins {
				failed[i] = f.Plugin + ": " + f.Reason
			}
		}
		details["plugins.failed"] = strings.Join(failed, "; ")
	}
	err := d.store.recordExecutionEvent(e.id, eventPlugins, details, d.now())
	switch {
	case errors.Is(err, errEnded):
		writeProblem(w, http.StatusConflict, errEnded.Error())
	case err != nil:
		d.serverError(w, "record the plugins event", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// harnessLoadedEvent records what Claude Code loaded in a headless
// Execution: the model, the effort that the wrapper gave, and the names of
// the plugins (with their versions), the skills and the agents.
func (d *Dispatcher) harnessLoadedEvent(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var ev dispatcherapi.HarnessLoaded
	if !decode(w, r, &ev, "the body must be a JSON object with model, effort, plugins, skills, agents and at") {
		return
	}
	plugins := make([]string, len(ev.Plugins))
	for i, p := range ev.Plugins {
		plugins[i] = strings.TrimSpace(p.Name + " " + p.Version)
	}
	details := map[string]any{"execution.id": e.id, "harness.wrapper_time": ev.At.UTC().Format(time.RFC3339Nano),
		"harness.model": ev.Model, "harness.effort": ev.Effort, "harness.plugins": strings.Join(plugins, ", "),
		"harness.skills": strings.Join(ev.Skills, ", "), "harness.agents": strings.Join(ev.Agents, ", ")}
	err := d.store.recordExecutionEvent(e.id, eventHarnessLoaded, details, d.now())
	switch {
	case errors.Is(err, errEnded):
		writeProblem(w, http.StatusConflict, errEnded.Error())
	case err != nil:
		d.serverError(w, "record the harness_loaded event", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
