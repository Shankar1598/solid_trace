package wrapper

import (
	"context"
	"fmt"

	"github.com/solidtrace/cli/dispatcherapi"
)

// harnessLoaded is what the init event of a headless harness says that
// Claude Code loaded, with the effort that the wrapper gave it.
func (e *execution) harnessLoaded(init map[string]any) dispatcherapi.HarnessLoaded {
	h := dispatcherapi.HarnessLoaded{Effort: e.task.Effort, Plugins: []dispatcherapi.LoadedPlugin{},
		Skills: stringList(init["skills"]), Agents: stringList(init["agents"]), At: e.cfg.clock().UTC()}
	h.Model, _ = init["model"].(string)
	plugins, _ := init["plugins"].([]any)
	for _, entry := range plugins {
		p, _ := entry.(map[string]any)
		name, _ := p["name"].(string)
		version, _ := p["version"].(string)
		if name != "" {
			h.Plugins = append(h.Plugins, dispatcherapi.LoadedPlugin{Name: name, Version: version})
		}
	}
	return h
}

func stringList(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// sendHarnessLoaded sends the harness call, with up to 3 tries in
// logsCallWait. A failure does not fail the Run: the Run only has no
// harness_loaded event.
func (e *execution) sendHarnessLoaded(h dispatcherapi.HarnessLoaded) {
	call, cancel := context.WithTimeout(context.Background(), logsCallWait)
	defer cancel()
	if _, err := e.client.callAgain(call, "harness", h, 3); err != nil {
		fmt.Fprintf(e.log, "wrapper: the harness call: %v\n", err)
	}
}
