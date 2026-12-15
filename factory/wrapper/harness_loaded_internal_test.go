package wrapper

import (
	"reflect"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestHarnessLoadedTakesTheInitEventsModelPluginVersionsSkillsAndAgentsAndTheGivenEffort(t *testing.T) {
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	e := &execution{cfg: config{clock: func() time.Time { return at }}, task: dispatcherapi.Task{Effort: "xhigh"}}
	init := map[string]any{"type": "system", "subtype": "init", "model": "claude-opus-5-5",
		"plugins": []any{
			map[string]any{"name": "pstack", "path": "/cache/pstack/0.15.51", "source": "pstack@inline", "version": "0.15.51"},
			map[string]any{"name": "cc-plugin-sec-default", "path": "builtin", "source": "cc-plugin-sec-default@builtin"},
			map[string]any{"path": "no-name"},
		},
		"skills": []any{"solidtrace:autobuild", 7}, "agents": []any{"general-purpose", "pstack:poteto-agent"}}
	want := dispatcherapi.HarnessLoaded{Model: "claude-opus-5-5", Effort: "xhigh",
		Plugins: []dispatcherapi.LoadedPlugin{{Name: "pstack", Version: "0.15.51"}, {Name: "cc-plugin-sec-default"}},
		Skills:  []string{"solidtrace:autobuild"}, Agents: []string{"general-purpose", "pstack:poteto-agent"}, At: at}
	if got := e.harnessLoaded(init); !reflect.DeepEqual(got, want) {
		t.Errorf("harnessLoaded gives %+v, want %+v", got, want)
	}
}
