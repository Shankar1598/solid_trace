package dispatcher

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// pluginsEvent records the plugins event of a task Run's Execution: the
// Claude Code plugins of the repository's settings that its harness loads,
// and the ones that failed, each with its reason.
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
