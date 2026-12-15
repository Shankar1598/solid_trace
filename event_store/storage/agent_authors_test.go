package storage

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/models"
)

var authorsAt = time.Date(2026, 11, 14, 11, 0, 0, 0, time.UTC)

func authorsEvent(sec int, kind, execution, message, text, actorKind, actorName string) models.Log {
	s := map[string]string{"event.kind": kind, "execution.id": execution, "actor.kind": actorKind, "actor.name": actorName}
	if message != "" {
		s["message.id"] = message
		s["message.sha256"] = TextSHA256(text)
	}
	return models.Log{Time: authorsAt.Add(time.Duration(sec) * time.Second), Attributes: models.Attributes{String: s}}
}

func authorsPerson(sec int, line, source, text string) AgentTimelineStep {
	return AgentTimelineStep{ID: uuid.New(), Time: authorsAt.Add(time.Duration(sec) * time.Second), Role: "person", UUID: line, SourceUUID: source, Text: text}
}

func authorOf(authors map[string]AgentAuthor, step AgentTimelineStep) string {
	a := authors[step.ID.String()]
	return a.Kind + ":" + a.Name
}

func TestAgentAuthors(t *testing.T) {
	events := []models.Log{
		authorsEvent(0, "execution_started", "x1", "t1", "Fix the cart total", "factory", "the factory"),
		authorsEvent(9, "message_delivered", "x1", "m-mid", "Also check the footer", "sender", "CI bot"),
		authorsEvent(590, "execution_started", "x2", "", "", "person", "Ana"),
		authorsEvent(591, "message_delivered", "x2", "m-first", "Use the shop style", "person", "Ana"),
		authorsEvent(605, "message_delivered", "x2", "w-1", "Continue", "schedule", "Nightly"),
		authorsEvent(606, "message_delivered", "x2", "w-2", "Continue", "tracker", "Bo"),
		authorsEvent(607, "message_written", "x2", "w-3", "Continue", "person", "Cy"),
		authorsEvent(1189, "take_over", "x3", "", "", "person", "Cy"),
		authorsEvent(1190, "execution_started", "x3", "", "", "person", "Cy"),
	}
	task := authorsPerson(0, "t1", "", "Fix the cart total")
	mid := authorsPerson(10, "q1", "m-mid", "Also check the footer")
	stray := authorsPerson(20, "s1", "", "A line that no event names")
	first := authorsPerson(600, "m-first", "", "Use the shop style")
	again1 := authorsPerson(610, "n1", "", "Continue")
	again2 := authorsPerson(620, "n2", "", "Continue")
	again3 := authorsPerson(630, "n3", "", "Continue")
	typed := authorsPerson(1200, "k1", "", "Show me the diff")

	authors := AgentAuthors(events, []AgentTimelineStep{task, mid, stray, first, again1, again2, again3, typed})
	for _, c := range []struct {
		what string
		step AgentTimelineStep
		want string
	}{
		{"the task", task, "factory:the factory"},
		{"a message during a tool call, by source_uuid", mid, "sender:CI bot"},
		{"the first message of an Execution", first, "person:Ana"},
		{"a line that no event names", stray, "not from a person:"},
		{"the first of two with the same text, by the hash", again1, "schedule:Nightly"},
		{"the second of two with the same text, by the hash", again2, "tracker:Bo"},
		{"a third with the text of a message that was only written", again3, "not from a person:"},
		{"a take-over Execution", typed, "person:Cy"},
	} {
		if got := authorOf(authors, c.step); got != c.want {
			t.Errorf("%s: expected %q, got %q", c.what, c.want, got)
		}
	}
}

func TestAgentAuthorsGivesTheFactoryTheTaskOfATakeOverThatStartsTheAgentSession(t *testing.T) {
	events := []models.Log{
		authorsEvent(1189, "take_over", "x3", "", "", "person", "Cy"),
		authorsEvent(1190, "execution_started", "x3", "task-x3", "Fix the cart total", "person", "Cy"),
	}
	task := authorsPerson(1191, "own-uuid", "", "Fix the cart total")
	typed := authorsPerson(1200, "k1", "", "Show me the diff")
	same := authorsPerson(1210, "k2", "", "Fix the cart total")
	authors := AgentAuthors(events, []AgentTimelineStep{task, typed, same})
	for _, c := range []struct {
		what string
		step AgentTimelineStep
		want string
	}{
		{"the task", task, "factory:the factory"},
		{"a line that the person typed", typed, "person:Cy"},
		{"a second line with the task's text", same, "person:Cy"},
	} {
		if got := authorOf(authors, c.step); got != c.want {
			t.Errorf("%s: expected %q, got %q", c.what, c.want, got)
		}
	}
}

func TestAgentAuthorsGivesTheAuthorOfAnEventThatArrivesLate(t *testing.T) {
	step := authorsPerson(10, "m-late", "", "One more thing")
	if got := authorOf(AgentAuthors(nil, []AgentTimelineStep{step}), step); got != "not from a person:" {
		t.Errorf("Expected no author before the event, got %q", got)
	}
	events := []models.Log{authorsEvent(0, "execution_started", "x1", "", "", "person", "Ana"),
		authorsEvent(9, "message_delivered", "x1", "m-late", "One more thing", "person", "Di")}
	if got := authorOf(AgentAuthors(events, []AgentTimelineStep{step}), step); got != "person:Di" {
		t.Errorf("Expected the author on the next read, got %q", got)
	}
}

func TestAgentAuthorsDoesNotDependOnTheOrderOfTheTakeOverEvent(t *testing.T) {
	typed := authorsPerson(1200, "k1", "", "Show me the diff")
	for _, c := range []struct {
		what   string
		events []models.Log
		want   string
	}{
		{"the take-over event after the started event", []models.Log{
			authorsEvent(1190, "execution_started", "x3", "", "", "person", "Cy"),
			authorsEvent(1191, "take_over", "x3", "", "", "person", "Cy"),
		}, "person:Cy"},
		{"two take-over events, the last wins", []models.Log{
			authorsEvent(1188, "take_over", "x3", "", "", "person", "Ana"),
			authorsEvent(1190, "execution_started", "x3", "", "", "person", "Cy"),
			authorsEvent(1191, "take_over", "x3", "", "", "person", "Cy"),
		}, "person:Cy"},
		{"a take-over event for an Execution that has no started event", []models.Log{
			authorsEvent(1190, "execution_started", "x2", "", "", "person", "Ana"),
			authorsEvent(1191, "take_over", "x3", "", "", "person", "Cy"),
		}, "not from a person:"},
	} {
		if got := authorOf(AgentAuthors(c.events, []AgentTimelineStep{typed}), typed); got != c.want {
			t.Errorf("%s: expected %q, got %q", c.what, c.want, got)
		}
	}
}

func TestTheTaskOfATakeOverIsTheFactorysAlsoAsASlashCommandOrInThePreV033Form(t *testing.T) {
	const oldNote = "You work in a SolidTrace factory Run. Use these commands:\n- 'solidtrace check' runs the checks.\n\nThe task:\n\n"
	for _, c := range []struct{ what, prompt, line string }{
		{"a slash command with arguments", "/solidtrace:autobuild Fix the cart",
			"<command-message>solidtrace:autobuild</command-message>\n<command-name>/solidtrace:autobuild</command-name>\n<command-args>Fix the cart</command-args>"},
		{"a slash command with no arguments", "/solidtrace:good-night",
			"<command-message>solidtrace:good-night</command-message>\n<command-name>/solidtrace:good-night</command-name>\n<command-args></command-args>"},
		{"a wrapper from before v0.33.0", "Fix the cart", oldNote + "Fix the cart"},
	} {
		t.Run(c.what, func(t *testing.T) {
			events := []models.Log{authorsEvent(0, "execution_started", "x1", "t1", c.prompt, "factory", "the factory")}
			task := authorsPerson(5, "own-uuid", "", c.line)
			if got := authorOf(AgentAuthors(events, []AgentTimelineStep{task}), task); got != "factory:the factory" {
				t.Errorf("the task's author is %q, want the factory", got)
			}
		})
	}
}
