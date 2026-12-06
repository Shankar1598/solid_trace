package agentprocessing

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/storage"
)

// The title of an Agent session (agent_sessions.title): the last
// custom-title of the main transcript, else its last ai-title, else the
// start of its first person message. A subagent's transcript gives none.

var titleSession = uuid.MustParse("7d3e9a1c-4b2f-4c6d-8e0a-1f3b5d7c9e2a")

// noteWithTaskList is the form of the factory's note (CommandsNote in
// cli/dispatcherapi) for a Project that has the task list on: the
// instruction to keep the Agent tasks is between the commands and the
// task. The other cases have the form with no instruction.
const noteWithTaskList = "You work in a SolidTrace factory Run. Use these commands:\n" +
	"- 'solidtrace check' runs the checks.\n\n" +
	"Keep a task list, so that a person can see your work at each time:\n" +
	"- 'solidtrace task add TITLE' adds a task.\n" +
	"- After a compaction of the context, run 'solidtrace task list' before you continue.\n\n" +
	"The task:\n\n"

func person(text string) string {
	return `{"type":"user","uuid":"p","timestamp":"2026-11-20T10:00:00Z","message":{"role":"user","content":` + string(quote(text)) + `}}`
}

func aiTitle(title string) string {
	return `{"type":"ai-title","aiTitle":` + string(quote(title)) + `,"sessionId":"x"}`
}

func customTitle(title string) string {
	return `{"type":"custom-title","customTitle":` + string(quote(title)) + `,"sessionId":"x"}`
}

func unitOf(path string, offset uint64, lines ...string) storage.AgentFileUnit {
	return storage.AgentFileUnit{
		SessionID: titleSession, Path: path, Version: 1, Offset: offset,
		Bytes:    []byte(strings.Join(lines, "\n") + "\n"),
		StoredAt: time.Date(2026, 11, 20, 10, 5, 0, 0, time.UTC),
		Session:  storage.AgentSession{Harness: "claude-code", Repository: "github.com/acme/shop"},
	}
}

// titleOf parses the ranges in order, and gives the title of the file at
// path as ClickHouse merges its rows: the max of their titles.
func titleOf(t *testing.T, path string, ranges ...[]storage.AgentFileUnit) storage.AgentTitle {
	t.Helper()
	var title storage.AgentTitle
	var state parseState
	for _, units := range ranges {
		var days []storage.AgentSessionDay
		_, days, _, state = parseUnits(units, 30, state)
		for _, d := range days {
			if d.Path == path && d.Title.After(title) {
				title = d.Title
			}
		}
	}
	return title
}

func TestTheTitleOfAnAgentSession(t *testing.T) {
	const main = "session.jsonl"
	cases := []struct {
		name  string
		lines []string
		want  string
	}{
		{"a custom-title wins over an ai-title", []string{person("Fix the cart"), customTitle("Cart fix"), aiTitle("Fix the cart page")}, "Cart fix"},
		{"a later ai-title wins over an earlier one", []string{person("Fix the cart"), aiTitle("Cart"), aiTitle("Cart page and checkout")}, "Cart page and checkout"},
		{"a later rename wins over an earlier one", []string{customTitle("First name"), aiTitle("Cart"), customTitle("Second name")}, "Second name"},
		{"a rename after an ai-title wins", []string{aiTitle("Cart"), customTitle("Factory build")}, "Factory build"},
		{"an ai-title after a rename does not win", []string{customTitle("Factory build"), aiTitle("Cart")}, "Factory build"},
		{"with no title, the first person message", []string{person("Fix the cart"), person("And the checkout")}, "Fix the cart"},
		{"the first person message on one line", []string{person("Fix the cart\n\nThe total is wrong   when a coupon is used")}, "Fix the cart The total is wrong when a coupon is used"},
		{"a slash command as the page shows it", []string{
			person("<command-message>review</command-message>\n<command-name>/review</command-name>\n<command-args>the cart PR</command-args>"),
		}, "/review the cart PR"},
		{"a shell command as the page shows it", []string{person("<bash-input>git status</bash-input>")}, "! git status"},
		{"the output of a shell command is not a person message", []string{
			person("<bash-stdout>On branch main</bash-stdout><bash-stderr></bash-stderr>"), person("Fix the cart"),
		}, "Fix the cart"},
		{"the output of a local command is not a person message", []string{
			person("<local-command-stdout>Kept model as Opus</local-command-stdout>"), person("Fix the cart"),
		}, "Fix the cart"},
		{"a message that is not from a person is not a title", []string{
			`{"type":"user","isMeta":true,"timestamp":"2026-11-20T10:00:00Z","message":{"role":"user","content":"Caveat: the messages below"}}`,
			person("Fix the cart"),
		}, "Fix the cart"},
		{"the first message of a Run gives its task, with no note of the factory's commands", []string{
			person("You work in a SolidTrace factory Run. Use these commands:\n- 'solidtrace check' runs the checks.\n\nThe task:\n\nFix the cart"),
		}, "Fix the cart"},
		{"the first message of a Run with the task list gives its task, with no note", []string{person(noteWithTaskList + "Fix the cart")},
			"Fix the cart"},
		{"a person's text with the marker of a task stays", []string{person("Fix the cart\nThe task:\n\nAnd the docs")}, "Fix the cart The task: And the docs"},
		{"a note of the factory's commands with no end stays", []string{person("You work in a SolidTrace factory Run. Fix the cart")},
			"You work in a SolidTrace factory Run. Fix the cart"},
		{"no title and no person message", []string{`{"type":"system","subtype":"x","content":"Started"}`}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := titleOf(t, main, []storage.AgentFileUnit{unitOf(main, 0, c.lines...)}).Text; got != c.want {
				t.Errorf("Expected the title %q, got %q", c.want, got)
			}
		})
	}

	t.Run("a long first person message is cut", func(t *testing.T) {
		got := titleOf(t, main, []storage.AgentFileUnit{unitOf(main, 0, person(strings.Repeat("word ", 40)))}).Text
		if want := strings.TrimSpace(strings.Repeat("word ", 16)) + "…"; got != want {
			t.Errorf("Expected the title %q, got %q", want, got)
		}
	})

	t.Run("a title over its limit is cut to the limit, the … included", func(t *testing.T) {
		for _, c := range []struct {
			line  func(string) string
			limit int
		}{{person, 80}, {aiTitle, 200}} {
			full := strings.Repeat("a", c.limit)
			for text, want := range map[string]string{full: full, full + "a": full[1:] + "…"} {
				if got := titleOf(t, main, []storage.AgentFileUnit{unitOf(main, 0, c.line(text))}).Text; got != want {
					t.Errorf("Expected the title %q of %d characters, got %q", want, c.limit, got)
				}
			}
		}
	})

	t.Run("the order goes on in a later range of the upload", func(t *testing.T) {
		first := unitOf(main, 0, person("Fix the cart"), customTitle("Cart fix"), aiTitle("Cart"))
		second := unitOf(main, uint64(len(first.Bytes)), aiTitle("Cart and checkout"), customTitle("Checkout"))
		if got := titleOf(t, main, []storage.AgentFileUnit{first}, []storage.AgentFileUnit{second}).Text; got != "Checkout" {
			t.Errorf("Expected the rename of the second range, got %q", got)
		}
		onlyAI := unitOf(main, uint64(len(first.Bytes)), aiTitle("Cart and checkout"))
		start := unitOf(main, 0, person("Fix the cart"), aiTitle("Cart"))
		onlyAI.Offset = uint64(len(start.Bytes))
		if got := titleOf(t, main, []storage.AgentFileUnit{start}, []storage.AgentFileUnit{onlyAI}).Text; got != "Cart and checkout" {
			t.Errorf("Expected the ai-title of the second range, got %q", got)
		}
		message := unitOf(main, uint64(len(start.Bytes)), person("And the checkout"))
		if got := titleOf(t, main, []storage.AgentFileUnit{unitOf(main, 0, person("Fix the cart"))}, []storage.AgentFileUnit{message}).Text; got != "Fix the cart" {
			t.Errorf("Expected the first person message of the first range, got %q", got)
		}
	})

	t.Run("a range without the start of the transcript gives no first person message", func(t *testing.T) {
		// As for an Agent session parsed before titles, which continues:
		// its first person message is in a range parsed before.
		later := unitOf(main, 4096, person("And the docs"))
		if got := titleOf(t, main, []storage.AgentFileUnit{later}); got != (storage.AgentTitle{}) {
			t.Errorf("Expected no title, got %+v", got)
		}
		later = unitOf(main, 4096, person("And the docs"), aiTitle("Docs"))
		if got := titleOf(t, main, []storage.AgentFileUnit{later}).Text; got != "Docs" {
			t.Errorf("Expected the ai-title, got %q", got)
		}
	})

	t.Run("a subagent's transcript gives no title", func(t *testing.T) {
		const subagent = "subagents/agent-a1.jsonl"
		units := []storage.AgentFileUnit{
			unitOf(main, 0, person("Fix the cart"), aiTitle("Cart")),
			unitOf(subagent, 0, person("Read the cart"), customTitle("Subagent name"), aiTitle("Reading the cart")),
		}
		if got := titleOf(t, main, units).Text; got != "Cart" {
			t.Errorf("Expected the main transcript's title, got %q", got)
		}
		if got := titleOf(t, subagent, units); got != (storage.AgentTitle{}) {
			t.Errorf("Expected no title for the subagent's transcript, got %+v", got)
		}
	})

	t.Run("a live Agent session uploaded in many small parts keeps its last ai-title", func(t *testing.T) {
		// As Claude Code writes a live Agent session: each turn is a person
		// message, then lines with no timestamp (last-prompt, ai-title, mode,
		// permission-mode), then the agent's reply. The hooks and the sweep
		// upload it in parts that start and end anywhere between lines: a
		// part can end on an ai-title, or hold only untimed lines. The parts
		// are on two stored days, and a subagent's parts come between them.
		var lines []string
		for turn := 1; turn <= 14; turn++ {
			at := time.Date(2026, 11, 22, 23, 40+turn, 0, 0, time.UTC).Format(time.RFC3339)
			lines = append(lines,
				`{"type":"user","uuid":"p","timestamp":"`+at+`","message":{"role":"user","content":"Turn `+fmt.Sprint(turn)+`"}}`,
				`{"type":"last-prompt","lastPrompt":"Turn `+fmt.Sprint(turn)+`","sessionId":"x"}`,
				aiTitle(fmt.Sprintf("Title %d", turn)),
				`{"type":"mode","mode":"default","sessionId":"x"}`,
				`{"type":"permission-mode","permissionMode":"default","sessionId":"x"}`,
				`{"type":"assistant","uuid":"a","timestamp":"`+at+`","message":{"id":"m`+fmt.Sprint(turn)+`","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"Done."}],"usage":{"input_tokens":1,"output_tokens":1}}}`,
			)
		}
		const subagent = "subagents/agent-a1.jsonl"
		for _, size := range []int{1, 2, 3, 5, 7} {
			var ranges [][]storage.AgentFileUnit
			var offset, subOffset uint64
			for start, part := 0, 0; start < len(lines); start, part = start+size, part+1 {
				unit := unitOf(main, offset, lines[start:min(start+size, len(lines))]...)
				// The first parts on one day, the others on the next.
				unit.StoredAt = time.Date(2026, 11, 22, 23, 50, 0, 0, time.UTC).Add(time.Duration(part) * 3 * time.Minute)
				offset += uint64(len(unit.Bytes))
				sub := unitOf(subagent, subOffset, person("Read the cart"), aiTitle("Reading the cart"))
				sub.StoredAt = unit.StoredAt
				subOffset += uint64(len(sub.Bytes))
				ranges = append(ranges, []storage.AgentFileUnit{sub, unit})
			}
			if got := titleOf(t, main, ranges...).Text; got != "Title 14" {
				t.Errorf("Parts of %d lines, a range each: expected the last ai-title, got %q", size, got)
			}
			var one []storage.AgentFileUnit
			for _, r := range ranges {
				one = append(one, r...)
			}
			if got := titleOf(t, main, one).Text; got != "Title 14" {
				t.Errorf("Parts of %d lines in one range: expected the last ai-title, got %q", size, got)
			}
		}
	})

	t.Run("a new version of the transcript has the title of its own lines", func(t *testing.T) {
		old := unitOf(main, 0, person("Fix the cart"), aiTitle("Cart"))
		trimmed := unitOf(main, 0, person("Fix the cart"), aiTitle("Cart and checkout"))
		trimmed.Version = 2
		_, days, _, _ := parseUnits([]storage.AgentFileUnit{old, trimmed}, 30, parseState{})
		for _, d := range days {
			if d.Version == 2 && d.Title.Text != "Cart and checkout" {
				t.Errorf("Expected the title of version 2, got %+v", d.Title)
			}
		}
	})

	t.Run("the custom-title's text is the Log's message", func(t *testing.T) {
		logs, _, _, _ := parseUnits([]storage.AgentFileUnit{unitOf(main, 0, customTitle("Factory build"))}, 30, parseState{})
		if len(logs[0]) != 1 || logs[0][0].Message != "Factory build" {
			t.Errorf("Expected one Log with the message %q, got %+v", "Factory build", logs[0])
		}
	})
}

// The current step of an Agent session: the last person message, the last
// agent text, the last tool call and the kind of the last line with a time
// of its own, of the main transcript only.

func agentLine(blocks string) string {
	return `{"type":"assistant","uuid":"a","timestamp":"2026-11-20T10:00:05Z","message":{"id":"m","role":"assistant","model":"claude-opus-5-5","content":[` + blocks + `]}}`
}

func userBlocks(blocks string) string {
	return `{"type":"user","uuid":"p","timestamp":"2026-11-20T10:00:06Z","message":{"role":"user","content":[` + blocks + `]}}`
}

func textBlock(text string) string {
	return `{"type":"text","text":` + string(quote(text)) + `}`
}

func toolBlock(name, input string) string {
	return `{"type":"tool_use","id":"toolu_1","name":"` + name + `","input":` + input + `}`
}

// stepOf parses the units in one range and gives the current step of the
// main transcript's row.
func stepOf(t *testing.T, units ...storage.AgentFileUnit) storage.CurrentStep {
	t.Helper()
	_, days, _, _ := parseUnits(units, 30, parseState{})
	for _, d := range days {
		if d.Path == "session.jsonl" {
			return d.CurrentStep
		}
	}
	t.Fatalf("Expected a row of the main transcript, got %+v", days)
	return storage.CurrentStep{}
}

func TestTheCurrentStepOfAnAgentSession(t *testing.T) {
	const main = "session.jsonl"
	const lostNote = "A message from the factory: the machine of this Run's last Execution stopped at 2026-11-20T10:00:00Z. This is a new Execution on a new machine."
	long := strings.Repeat("a", 200)
	cases := []struct {
		name  string
		lines []string
		want  storage.CurrentStep
	}{
		{"the last of each value", []string{
			person("Fix the cart"), agentLine(textBlock("I read the cart.")), agentLine(toolBlock("Bash", `{"command":"ls","description":"List the files"}`)),
			person("And the\n\ncheckout"), agentLine(textBlock("First.") + "," + textBlock("I fix\nthe checkout.")),
			agentLine(toolBlock("Bash", `{"command":"go test","description":"Run the tests"}`)),
		}, storage.CurrentStep{PersonMessage: "And the checkout", AgentText: "I fix the checkout.", ToolName: "Bash",
			ToolDescription: "Run the tests", LastLineKind: "assistant/tool_use"}},
		{"a tool call with no description gives its name only", []string{
			agentLine(toolBlock("Bash", `{"description":"Run the tests"}`)), agentLine(toolBlock("Read", `{"file_path":"cart.go"}`)),
		}, storage.CurrentStep{ToolName: "Read", LastLineKind: "assistant/tool_use"}},
		{"a description that is not a string is none", []string{agentLine(toolBlock("Plan", `{"description":["x"]}`))},
			storage.CurrentStep{ToolName: "Plan", LastLineKind: "assistant/tool_use"}},
		{"a server-side tool call is a tool call", []string{agentLine(`{"type":"server_tool_use","id":"s","name":"web_search","input":{}}`)},
			storage.CurrentStep{ToolName: "web_search", LastLineKind: "assistant/server_tool_use"}},
		{"thinking is not agent text", []string{agentLine(textBlock("Done.")), agentLine(`{"type":"thinking","thinking":"Hmm"}`)},
			storage.CurrentStep{AgentText: "Done.", LastLineKind: "assistant/thinking"}},
		{"a slash command as the page shows it", []string{
			person("<command-name>/review</command-name>\n<command-args>the cart PR</command-args>"),
		}, storage.CurrentStep{PersonMessage: "/review the cart PR", LastLineKind: "user"}},
		{"a compaction summary and the output of a command are not person messages", []string{
			person("Fix the cart"),
			`{"type":"user","isCompactSummary":true,"timestamp":"2026-11-20T10:00:06Z","message":{"role":"user","content":"This conversation continues"}}`,
			person("<local-command-stdout>Compacted</local-command-stdout>"),
		}, storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user/command_output"}},
		{"the first message of a Run gives its task, with no note of the factory's commands", []string{
			person("You work in a SolidTrace factory Run. Use these commands:\n- 'solidtrace check' runs the checks.\n\nThe task:\n\nFix the cart"),
		}, storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user"}},
		{"the first message of a Run with the task list gives its task, with no note", []string{person(noteWithTaskList + "Fix the cart")},
			storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user"}},
		{"the first message of a Run after a lost machine gives its task, with no note", []string{
			person("You work in a SolidTrace factory Run. Use these commands:\n\nThe task:\n\nFix the cart\n\n" + lostNote),
		}, storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user"}},
		{"the note of a lost machine is not a person message", []string{person("Fix the cart"), person(lostNote)},
			storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user"}},
		{"the note of a take-over is not a person message", []string{person("Fix the cart"), person("A message from the factory: the take-over of this Run by Ada ended at 2026-11-20T10:00:00Z. This is a new Execution.")},
			storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user"}},
		{"the note of a lost wrapper is not a person message", []string{person("Fix the cart"), person("A message from the factory: the wrapper of this Run's last Execution ended with no end call at 2026-11-20T10:00:00Z.")},
			storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user"}},
		{"the first message of a Run after a take-over gives its task, with no note", []string{
			person("You work in a SolidTrace factory Run. Use these commands:\n\nThe task:\n\nFix the cart\n\nA message from the factory: the take-over of this Run by Ada ended at 2026-11-20T10:00:00Z."),
		}, storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user"}},
		{"a person's text that has only a part of the note's start stays", []string{person("A message from the factory: stop")},
			storage.CurrentStep{PersonMessage: "A message from the factory: stop", LastLineKind: "user"}},
		{"a person's text with the marker of a task stays", []string{person("Fix the cart\nThe task:\n\nAnd the docs")},
			storage.CurrentStep{PersonMessage: "Fix the cart The task: And the docs", LastLineKind: "user"}},
		{"a note of the factory's commands with no end stays", []string{person("You work in a SolidTrace factory Run. Fix the cart")},
			storage.CurrentStep{PersonMessage: "You work in a SolidTrace factory Run. Fix the cart", LastLineKind: "user"}},
		{"the marker of an interruption is not a person message", []string{
			person("Fix the cart"), userBlocks(textBlock("[Request interrupted by user]")), userBlocks(textBlock("[Request interrupted by user for tool use]")),
		}, storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user/interruption"}},
		{"a person message that starts with the marker stays", []string{
			person("[Request interrupted by user] Why?"),
		}, storage.CurrentStep{PersonMessage: "[Request interrupted by user] Why?", LastLineKind: "user"}},
		{"a synthetic line gives no agent text", []string{
			agentLine(textBlock("I read the cart.")), strings.Replace(agentLine(textBlock("API Error")), "claude-opus-5-5", "<synthetic>", 1),
		}, storage.CurrentStep{AgentText: "I read the cart.", LastLineKind: "assistant/text"}},
		{"a sidechain line changes nothing", []string{
			person("Fix the cart"),
			strings.Replace(agentLine(textBlock("Found it.")+","+toolBlock("Read", `{}`)), "{", `{"isSidechain":true,`, 1),
		}, storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user"}},
		{"a line with no timestamp is not the last line", append([]string{person("Fix the cart")}, untimed...),
			storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user"}},
		{"the end of a turn", []string{
			agentLine(textBlock("Done.")), `{"type":"system","subtype":"stop_hook_summary","timestamp":"2026-11-20T10:00:07Z"}`,
		}, storage.CurrentStep{AgentText: "Done.", LastLineKind: "system/stop_hook_summary"}},
		{"a text of 200 characters stays", []string{person(long)}, storage.CurrentStep{PersonMessage: long, LastLineKind: "user"}},
		{"a text over 200 characters is cut", []string{
			person(long + "a"), agentLine(textBlock(long + "é")), agentLine(toolBlock("Bash", `{"description":"`+long+`a"}`)),
		}, storage.CurrentStep{PersonMessage: long[:199] + "…", AgentText: long[:199] + "…", ToolName: "Bash",
			ToolDescription: long[:199] + "…", LastLineKind: "assistant/tool_use"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := stepOf(t, unitOf(main, 0, c.lines...)); got != c.want {
				t.Errorf("Expected %+v, got %+v", c.want, got)
			}
		})
	}

	t.Run("a subagent's transcript changes nothing", func(t *testing.T) {
		units := []storage.AgentFileUnit{
			unitOf(main, 0, person("Fix the cart")),
			unitOf("subagents/agent-a1.jsonl", 0, person("Read the cart"), agentLine(textBlock("Found it.")), agentLine(toolBlock("Read", `{}`))),
		}
		if got, want := stepOf(t, units...), (storage.CurrentStep{PersonMessage: "Fix the cart", LastLineKind: "user"}); got != want {
			t.Errorf("Expected %+v, got %+v", want, got)
		}
		_, days, _, _ := parseUnits(units, 30, parseState{})
		for _, d := range days {
			if d.Path != main && d.CurrentStep != (storage.CurrentStep{}) {
				t.Errorf("Expected no current step of the subagent's transcript, got %+v", d.CurrentStep)
			}
		}
	})

	t.Run("a range parsed again gives the same rows", func(t *testing.T) {
		units := []storage.AgentFileUnit{unitOf(main, 0, person("Fix the cart"), agentLine(textBlock("Done.")), agentLine(toolBlock("Read", `{}`)))}
		_, first, _, _ := parseUnits(units, 30, parseState{})
		_, again, _, _ := parseUnits(units, 30, parseState{})
		if !reflect.DeepEqual(first, again) {
			t.Errorf("Expected %+v, got %+v", first, again)
		}
	})
}
