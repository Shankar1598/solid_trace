package review

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Digest struct {
	Sessions                  []SessionTitle `json:"sessions"`
	Reviews                   int            `json:"reviews"`
	Plugin                    string         `json:"plugin,omitempty"`
	Events                    []Entry        `json:"events"`
	all                       []Entry
	start, reviewed, pluginAt time.Time
}

type SessionTitle struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type Kind string

const (
	KindTask        Kind = "task"
	KindReviewStart Kind = "review_start"
	KindAgentText   Kind = "agent_text"
	KindSubagent    Kind = "subagent_report"
	KindDelegate    Kind = "delegate"
	KindFindings    Kind = "findings"
	KindPerson      Kind = "person"
	KindEdit        Kind = "edit"
	KindCommit      Kind = "commit"
)

type Trigger string

const (
	TriggerPerson Trigger = "person"
	TriggerAgent  Trigger = "agent"
)

type Entry struct {
	Seq            int             `json:"seq"`
	Session        string          `json:"session"`
	UUID           string          `json:"uuid"`
	Time           string          `json:"time"`
	Kind           Kind            `json:"kind"`
	Text           string          `json:"text,omitempty"`
	Skill          string          `json:"skill,omitempty"`
	Trigger        Trigger         `json:"trigger,omitempty"`
	Args           string          `json:"args,omitempty"`
	Findings       json.RawMessage `json:"findings,omitempty"`
	Error          string          `json:"error,omitempty"`
	Writer         string          `json:"writer,omitempty"`
	Plugin         string          `json:"plugin,omitempty"`
	Cost           *Cost           `json:"cost,omitempty"`
	Tool           string          `json:"tool,omitempty"`
	File           string          `json:"file,omitempty"`
	Command        string          `json:"command,omitempty"`
	ReviewFindings []string        `json:"review_findings,omitempty"`
	gated          bool
	spanStart      time.Time
}

const DefaultSkills = `(^|:)(review|interrogate)$|-review$`

const (
	maxText       = 4000
	maxSubagent   = 8000
	maxPrompt     = 1500
	maxCommand    = 300
	reviewTrailer = "Review-Findings:"
)

var agentTools = map[string]bool{"Agent": true, "Task": true}

// A subagent that runs in the background reports in a later message: a
// hand-back message, or a task notification with its result.
const (
	handBack        = "<agent-message"
	asyncLaunched   = "Async agent launched"
	minNoticeResult = 300
)

const findingsFence = "```solidtrace-findings"

// noClosingFence is the error of a block that has no closing fence, such
// as the end of an output that Claude Code cut.
const noClosingFence = "the solidtrace-findings block has no closing ```"

var editTools = map[string]string{
	"Edit":         "file_path",
	"Write":        "file_path",
	"MultiEdit":    "file_path",
	"NotebookEdit": "notebook_path",
}

// notFromThePerson are the starts of user text that Claude Code writes
// itself: the notice of a background task's end, and a slash command's
// output and caveat.
var notFromThePerson = []string{
	"<task-notification>",
	"<local-command-stdout>",
	"<local-command-stderr>",
	"<local-command-caveat>",
}

type Subagent struct {
	ID         string
	Transcript io.Reader
}

func Read(r io.Reader, id string, skills *regexp.Regexp, subagents ...Subagent) (Digest, error) {
	b := builder{
		skills:     skills,
		subagents:  map[string]bool{},
		asks:       map[string]bool{},
		blockCalls: map[string]blockCall{},
		edits:      map[string]int{},
		rejected:   map[int]bool{},
		paths:      paths{tops: topLevels{}},
	}
	if err := eachLine(r, b.add); err != nil {
		return Digest{}, err
	}
	if b.session != "" {
		id = b.session
	}
	var main []Entry
	for i, e := range b.events {
		if !b.rejected[i] {
			main = append(main, e)
		}
	}
	sources := [][]Entry{main}
	reviewed := b.reviewedAt
	var subagentReview time.Time
	spends := []transcriptSpend{b.ctx.spend}
	for _, s := range subagents {
		found, spend, err := subagentBlocks(s.Transcript, s.ID)
		if err != nil {
			return Digest{}, err
		}
		times := eventTimes(found)
		if i := slices.IndexFunc(found, isReview); i >= 0 && (subagentReview.IsZero() || times[i].Before(subagentReview)) {
			subagentReview = times[i]
		}
		sources = append(sources, found)
		spends = append(spends, spend)
	}
	for i, events := range sources {
		setCosts(events, spends[i], spends[1:])
	}
	events := mergeByTime(sources)
	if !subagentReview.IsZero() && (reviewed.IsZero() || subagentReview.Before(reviewed)) {
		reviewed = subagentReview
		for i, t := range eventTimes(events) {
			if events[i].gated && !t.Before(reviewed) {
				events[i].gated = false
			}
		}
	}
	for i := range events {
		events[i].Session = id
	}
	if events == nil {
		events = []Entry{}
	}
	d := Digest{
		Sessions: []SessionTitle{{ID: id, Title: b.titles.title()}},
		Reviews:  b.reviews,
		Plugin:   b.ctx.version,
		all:      events,
		start:    b.start,
		reviewed: reviewed,
		pluginAt: b.ctx.versionAt,
	}
	d.Events = Merge(Digest{Sessions: d.Sessions, Events: d.timeline(false)}).Events
	return d, nil
}

func subagentBlocks(r io.Reader, id string) ([]Entry, transcriptSpend, error) {
	calls := map[string]blockCall{}
	var ctx blockContext
	var out []Entry
	err := eachLine(r, func(l line) {
		ctx.clock(l)
		ctx.see(l)
		n := len(out)
		defer func() { ctx.mark(out[n:]) }()
		var m message
		if json.Unmarshal(l.Message, &m) != nil {
			return
		}
		if l.Type == "assistant" {
			ctx.count(m)
		}
		writer := id
		if l.AgentID != "" {
			writer = l.AgentID
		}
		for _, bl := range blocksOf(m.Content) {
			if l.Type == "assistant" && bl.Type == "tool_use" {
				if call, ok := blockCallOf(bl); ok {
					calls[bl.ID] = call
				}
			}
			if call, ok := calls[bl.ToolUseID]; ok && l.Type == "user" && bl.Type == "tool_result" {
				for _, e := range call.entries(l, bl) {
					e.Writer = writer
					out = append(out, e)
				}
			}
		}
	})
	return out, ctx.spend, err
}

type blockCall struct {
	bodies []string
	block  bool
}

func blockCallOf(bl block) (blockCall, bool) {
	if bl.Name != "Bash" {
		return blockCall{}, false
	}
	var input struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(bl.Input, &input)
	bodies, ok, isBlock := blockCommand(input.Command)
	return blockCall{bodies: bodies, block: isBlock}, ok
}

func (c blockCall) entries(l line, result block) []Entry {
	text, _ := contentText(result.Content)
	found := findings(l, text)
	printed := found
	if n := len(found); n > 0 && found[n-1].Error == noClosingFence {
		printed = found[:n-1]
	}
	if !result.IsError && len(printed) < len(c.bodies) && !strings.Contains(text, blockRefusal) {
		found = c.withBodies(l, printed)
	}
	if len(found) == 0 && c.block && !result.IsError {
		e := newEntry(l, KindFindings)
		e.Findings, e.Error = json.RawMessage("null"), "the output of the solidtrace review command has no solidtrace-findings block"
		found = []Entry{e}
	}
	return found
}

// blockRefusal starts each problem that review block prints. A call that it
// refused has bodies that are not blocks of the record.
const blockRefusal = "solidtrace review block: "

// withBodies is printed with the bodies that are not in it, in the order of
// the commands: any of them can have its output in a file.
func (c blockCall) withBodies(l line, printed []Entry) []Entry {
	left := slices.Clone(printed)
	var all []Entry
	for _, body := range c.bodies {
		e := blockEntry(l, []byte(body))
		if i := slices.IndexFunc(left, func(p Entry) bool { return sameBlock(p.Findings, e.Findings) }); i >= 0 {
			e = left[i]
			left = slices.Delete(left, i, i+1)
		}
		all = append(all, e)
	}
	return append(all, left...)
}

// sameBlock is true for the stdin of a command and the block that it printed
// for it: the command can change the commits and the order of the keys.
func sameBlock(a, b json.RawMessage) bool {
	type name struct {
		Run, Update json.Number
		Skill       string
	}
	var x, y name
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil || x == (name{}) {
		return bytes.Equal(a, b)
	}
	return x == y
}

func Merge(digests ...Digest) Digest {
	var first time.Time
	for _, d := range digests {
		if !d.reviewed.IsZero() && (first.IsZero() || d.reviewed.Before(first)) {
			first = d.reviewed
		}
	}
	all := Digest{Sessions: []SessionTitle{}, Events: []Entry{}}
	sources := make([][]Entry, len(digests))
	var pluginAt time.Time
	for i, d := range digests {
		all.Sessions = append(all.Sessions, d.Sessions...)
		all.Reviews += d.Reviews
		if d.pluginAt.After(pluginAt) {
			all.Plugin, pluginAt = d.Plugin, d.pluginAt
		}
		sources[i] = d.timeline(!first.IsZero() && d.start.After(first))
	}
	for _, e := range mergeByTime(sources) {
		e.Seq = len(all.Events)
		all.Events = append(all.Events, e)
	}
	return all
}

func mergeByTime(sources [][]Entry) []Entry {
	heads := make([]int, len(sources))
	times := make([][]time.Time, len(sources))
	for i, events := range sources {
		times[i] = eventTimes(events)
	}
	var out []Entry
	for {
		next := -1
		for i, events := range sources {
			if heads[i] < len(events) && (next < 0 || times[i][heads[i]].Before(times[next][heads[next]])) {
				next = i
			}
		}
		if next < 0 {
			return out
		}
		out = append(out, sources[next][heads[next]])
		heads[next]++
	}
}

func (d Digest) timeline(keepGated bool) []Entry {
	if d.all == nil {
		return d.Events
	}
	var events []Entry
	for _, e := range d.all {
		if keepGated || !e.gated {
			events = append(events, e)
		}
	}
	return events
}

func eventTimes(events []Entry) []time.Time {
	times := make([]time.Time, len(events))
	var last time.Time
	for i, e := range events {
		if t, err := time.Parse(time.RFC3339Nano, e.Time); err == nil {
			last = t
		}
		times[i] = last
	}
	return times
}

// eachLine gives each line of a transcript to add. A line that is not
// valid JSON is skipped: a live transcript can end in a part of a line.
func eachLine(r io.Reader, add func(line)) error {
	in := bufio.NewReader(r)
	for {
		raw, err := in.ReadBytes('\n')
		if len(raw) > 0 {
			var l line
			if json.Unmarshal(raw, &l) == nil {
				add(l)
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type line struct {
	Type             string          `json:"type"`
	UUID             string          `json:"uuid"`
	Timestamp        string          `json:"timestamp"`
	SessionID        string          `json:"sessionId"`
	Cwd              string          `json:"cwd"`
	GitBranch        string          `json:"gitBranch"`
	CustomTitle      string          `json:"customTitle"`
	AITitle          string          `json:"aiTitle"`
	IsSidechain      bool            `json:"isSidechain"`
	AgentID          string          `json:"agentId"`
	IsMeta           bool            `json:"isMeta"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	Effort           string          `json:"effort"`
	Origin           *origin         `json:"origin"`
	Message          json.RawMessage `json:"message"`
	Attachment       json.RawMessage `json:"attachment"`
}

// origin is who gave Claude Code a message: "human" for a person. Older
// versions of Claude Code do not write it.
type origin struct {
	Kind string `json:"kind"`
}

func (o *origin) notAPerson() bool { return o != nil && o.Kind != "" && o.Kind != "human" }

type message struct {
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
	ID      string          `json:"id"`
	Usage   usage           `json:"usage"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type queuedCommand struct {
	Type        string          `json:"type"`
	Prompt      json.RawMessage `json:"prompt"`
	CommandMode string          `json:"commandMode"`
	IsMeta      bool            `json:"isMeta"`
	Origin      *origin         `json:"origin"`
}

type builder struct {
	skills                 *regexp.Regexp
	session                string
	titles                 titles
	reviews                int
	events                 []Entry
	hasTask                bool
	reviewed               bool
	start, now, reviewedAt time.Time
	subagents              map[string]bool
	asks                   map[string]bool
	blockCalls             map[string]blockCall
	edits                  map[string]int
	rejected               map[int]bool
	paths                  paths
	ctx                    blockContext
}

func (b *builder) add(l line) {
	b.titles.add(l)
	b.ctx.clock(l)
	// A compact summary is Claude Code's own retelling of the session, and it
	// can quote a findings block or a hand-back.
	if l.IsSidechain || l.IsCompactSummary {
		return
	}
	b.ctx.see(l)
	n := len(b.events)
	defer func() { b.ctx.mark(b.events[n:]) }()
	if b.session == "" {
		b.session = l.SessionID
	}
	if t, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil {
		if b.start.IsZero() {
			b.start = t
		}
		b.now = t
	}
	b.paths.see(l.Cwd)
	switch l.Type {
	case "assistant":
		var m message
		if json.Unmarshal(l.Message, &m) != nil {
			return
		}
		b.ctx.count(m)
		// A <synthetic> message is Claude Code's own, such as an API error.
		if m.Model == "<synthetic>" {
			return
		}
		for _, bl := range blocksOf(m.Content) {
			b.assistantBlock(l, bl)
		}
	case "user":
		if text, ok := personText(l); ok {
			b.personMessage(l, text)
		} else {
			b.toolResults(l)
		}
	case "attachment":
		if text, ok := queuedPersonText(l); ok {
			b.personMessage(l, text)
		} else if text, ok := queuedNotice(l); ok {
			b.notice(l, text)
		}
	}
}

func newEntry(l line, kind Kind) Entry {
	return Entry{UUID: l.UUID, Time: l.Timestamp, Kind: kind}
}

func (b *builder) markReviewed() {
	if !b.reviewed {
		b.reviewed, b.reviewedAt = true, b.now
	}
}

func (b *builder) addGated(e Entry) int {
	e.gated = !b.reviewed
	b.events = append(b.events, e)
	return len(b.events) - 1
}

func (b *builder) assistantBlock(l line, bl block) {
	switch bl.Type {
	case "text":
		if strings.TrimSpace(bl.Text) == "" {
			return
		}
		found := findings(l, bl.Text)
		if slices.ContainsFunc(found, isReview) {
			b.markReviewed()
		}
		e := newEntry(l, KindAgentText)
		e.Text = cut(bl.Text, maxText)
		b.addGated(e)
		b.events = append(b.events, found...)
	case "tool_use":
		var input struct {
			Skill        string `json:"skill"`
			Args         string `json:"args"`
			Command      string `json:"command"`
			FilePath     string `json:"file_path"`
			NotebookPath string `json:"notebook_path"`
			Description  string `json:"description"`
			Prompt       string `json:"prompt"`
		}
		_ = json.Unmarshal(bl.Input, &input)
		if bl.Name == "Skill" && input.Skill != "" && b.skills.MatchString(input.Skill) {
			b.reviewStart(l, input.Skill, TriggerAgent, input.Args)
			return
		}
		if bl.Name == "AskUserQuestion" {
			b.asks[bl.ID] = true
		}
		if call, ok := blockCallOf(bl); ok {
			b.blockCalls[bl.ID] = call
		}
		if agentTools[bl.Name] {
			b.subagents[bl.ID] = true
			e := newEntry(l, KindDelegate)
			e.Text = cut(strings.TrimSpace(input.Description+"\n\n"+input.Prompt), maxPrompt)
			b.events = append(b.events, e)
		}
		if field, ok := editTools[bl.Name]; ok {
			path := input.FilePath
			if field == "notebook_path" {
				path = input.NotebookPath
			}
			e := newEntry(l, KindEdit)
			e.Tool, e.File = bl.Name, b.paths.relative(l.Cwd, path)
			b.edits[bl.ID] = b.addGated(e)
		}
		if bl.Name == "Bash" {
			if messages := commitMessages(input.Command); len(messages) > 0 {
				e := newEntry(l, KindCommit)
				e.Command = cut(input.Command, maxCommand)
				e.ReviewFindings = reviewTrailers(messages)
				b.events = append(b.events, e)
			}
		}
	}
}

func (b *builder) personMessage(l line, text string) {
	name, isCommand := tagText(text, "command-name")
	args, _ := tagText(text, "command-args")
	name = strings.TrimPrefix(name, "/")
	if isCommand {
		text = strings.TrimSpace("/" + name + " " + args)
	}
	isReview := isCommand && name != "" && b.skills.MatchString(name)
	isTask := !b.hasTask && (!isCommand || name != "" && !housekeeping[name])
	if isTask {
		b.hasTask = true
		e := newEntry(l, KindTask)
		e.Text = cut(text, maxText)
		b.events = append(b.events, e)
	}
	if isReview {
		b.reviewStart(l, name, TriggerPerson, args)
		return
	}
	if isTask || !b.hasTask {
		return
	}
	b.person(l, text)
}

var housekeeping = map[string]bool{
	"add-dir": true, "agents": true, "bashes": true, "clear": true, "compact": true, "config": true,
	"context": true, "cost": true, "doctor": true, "effort": true, "exit": true, "export": true,
	"fast": true, "help": true, "hooks": true, "ide": true, "keybindings": true, "login": true,
	"logout": true, "mcp": true, "memory": true, "model": true, "output-style": true,
	"permissions": true, "plugin": true, "privacy-settings": true, "quit": true,
	"release-notes": true, "rename": true, "resume": true, "rewind": true, "status": true,
	"statusline": true, "tasks": true, "terminal-setup": true, "theme": true, "todos": true,
	"upgrade": true, "usage": true, "vim": true,
}

func (b *builder) person(l line, text string) {
	e := newEntry(l, KindPerson)
	e.Text = cut(strings.TrimSpace(text), maxText)
	b.events = append(b.events, e)
}

func (b *builder) reviewStart(l line, skill string, trigger Trigger, args string) {
	b.markReviewed()
	b.reviews++
	b.ctx.startSpan()
	e := newEntry(l, KindReviewStart)
	e.Skill, e.Trigger, e.Args = skill, trigger, strings.TrimSpace(args)
	b.events = append(b.events, e)
}

// What Claude Code writes in the tool result of a question to the person,
// and of a tool use that the person rejected.
const (
	answered        = "User has answered your questions:"
	answeredEnd     = "You can now continue with the user's answers in mind."
	rejected        = "The user doesn't want to proceed with this tool use."
	rejectedBecause = "the user said:"
)

func (b *builder) toolResults(l line) {
	var m message
	if json.Unmarshal(l.Message, &m) != nil {
		return
	}
	var s string
	if json.Unmarshal(m.Content, &s) != nil {
		var parts []string
		for _, bl := range blocksOf(m.Content) {
			switch bl.Type {
			case "tool_result":
				b.toolResult(l, bl)
			case "text":
				parts = append(parts, bl.Text)
			}
		}
		s = strings.Join(parts, "\n")
	}
	if strings.Contains(s, handBack) {
		b.report(l, s)
	} else {
		b.notice(l, s)
	}
}

func (b *builder) toolResult(l line, bl block) {
	text, _ := contentText(bl.Content)
	if bl.IsError {
		if i, ok := b.edits[bl.ToolUseID]; ok {
			b.rejected[i] = true
		}
		_, words, said := strings.Cut(text, rejectedBecause)
		if said && strings.TrimSpace(words) != "" {
			b.person(l, words)
		}
		if said || strings.HasPrefix(strings.TrimSpace(text), rejected) {
			return
		}
	}
	if call, ok := b.blockCalls[bl.ToolUseID]; ok {
		found := call.entries(l, bl)
		if !bl.IsError || len(found) > 0 {
			if slices.ContainsFunc(found, isReview) || len(found) == 0 {
				b.markReviewed()
			}
			b.events = append(b.events, found...)
		}
		return
	}
	if answers, ok := strings.CutPrefix(strings.TrimSpace(text), answered); ok && b.asks[bl.ToolUseID] {
		b.person(l, strings.TrimSuffix(strings.TrimSpace(answers), answeredEnd))
		return
	}
	if b.subagents[bl.ToolUseID] && !strings.HasPrefix(text, asyncLaunched) {
		b.report(l, text)
	}
}

func (b *builder) notice(l line, s string) {
	if !strings.HasPrefix(strings.TrimSpace(s), "<task-notification>") {
		return
	}
	if result, ok := noticeResult(s); ok && (len(result) >= minNoticeResult || len(findings(l, result)) > 0) {
		b.report(l, result)
	}
}

// noticeResult is the text of a task notification's <result>: up to the
// last </result> before </task-notification>, because a report can quote
// </result>.
func noticeResult(s string) (string, bool) {
	_, after, ok := strings.Cut(s, "<result>")
	if !ok {
		return "", false
	}
	if i := strings.LastIndex(after, "</task-notification>"); i >= 0 {
		after = after[:i]
	}
	i := strings.LastIndex(after, "</result>")
	if i < 0 {
		return "", false
	}
	return strings.TrimSpace(after[:i]), true
}

func (b *builder) report(l line, text string) {
	found := findings(l, text)
	if slices.ContainsFunc(found, isReview) {
		b.markReviewed()
	}
	e := newEntry(l, KindSubagent)
	e.Text = cut(strings.TrimSpace(text), maxSubagent)
	b.addGated(e)
	b.events = append(b.events, found...)
}

func findings(l line, text string) []Entry {
	var out []Entry
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != findingsFence {
			continue
		}
		start, end := i+1, -1
		for j := start; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "```" {
				end = j
				break
			}
		}
		if end < 0 {
			e := newEntry(l, KindFindings)
			e.Findings, e.Error = json.RawMessage("null"), noClosingFence
			return append(out, e)
		}
		i = end
		out = append(out, blockEntry(l, []byte(strings.Join(lines[start:end], "\n"))))
	}
	return out
}

func isReview(e Entry) bool {
	return !isDecisionBlock(e.Findings)
}

func isDecisionBlock(raw json.RawMessage) bool {
	var b struct {
		Run, Update, Decisions json.RawMessage
	}
	return json.Unmarshal(raw, &b) == nil && b.Run == nil && b.Update == nil && len(b.Decisions) > 0 && string(b.Decisions) != "null"
}

func blockEntry(l line, body []byte) Entry {
	e := newEntry(l, KindFindings)
	e.Findings = json.RawMessage("null")
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		e.Error = err.Error()
		return e
	}
	if _, ok := v.(map[string]any); !ok {
		e.Error = "the solidtrace-findings block is not a JSON object"
		return e
	}
	// json.Compact keeps the block's own key order and its <, > and &.
	var compact bytes.Buffer
	_ = json.Compact(&compact, body)
	e.Findings = compact.Bytes()
	return e
}

func personText(l line) (string, bool) {
	if l.IsMeta || l.IsCompactSummary || l.Origin.notAPerson() {
		return "", false
	}
	var m message
	if json.Unmarshal(l.Message, &m) != nil {
		return "", false
	}
	text, ok := contentText(m.Content)
	return text, ok && fromThePerson(text)
}

// queuedPersonText is the text of a message that a person sent while the
// agent worked, which Claude Code writes as a queued_command attachment.
// Claude Code queues a background task's notice in the same way.
func queuedPersonText(l line) (string, bool) {
	var a queuedCommand
	if json.Unmarshal(l.Attachment, &a) != nil || a.Type != "queued_command" {
		return "", false
	}
	if a.IsMeta || a.CommandMode == "task-notification" || a.Origin.notAPerson() || l.Origin.notAPerson() {
		return "", false
	}
	text, ok := contentText(a.Prompt)
	return text, ok && fromThePerson(text)
}

func queuedNotice(l line) (string, bool) {
	var a queuedCommand
	if json.Unmarshal(l.Attachment, &a) != nil || a.Type != "queued_command" || a.CommandMode != "task-notification" {
		return "", false
	}
	return contentText(a.Prompt)
}

func fromThePerson(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	for _, start := range notFromThePerson {
		if strings.HasPrefix(trimmed, start) {
			return false
		}
	}
	return true
}

func contentText(raw json.RawMessage) (string, bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, true
	}
	var parts []string
	for _, bl := range blocksOf(raw) {
		switch bl.Type {
		case "tool_result":
			return "", false
		case "text":
			parts = append(parts, bl.Text)
		default:
			parts = append(parts, "["+bl.Type+"]")
		}
	}
	return strings.Join(parts, "\n"), len(parts) > 0
}

func blocksOf(raw json.RawMessage) []block {
	var blocks []block
	_ = json.Unmarshal(raw, &blocks)
	return blocks
}

func tagText(text, name string) (string, bool) {
	_, after, ok := strings.Cut(text, "<"+name+">")
	if !ok {
		return "", false
	}
	inside, _, ok := strings.Cut(after, "</"+name+">")
	return strings.TrimSpace(inside), ok
}

func cut(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

type paths struct {
	tops  topLevels
	start string
}

func (p *paths) see(cwd string) {
	if p.start == "" {
		p.start = cwd
	}
}

func (p *paths) relative(cwd, path string) string {
	if cwd != "" && filepath.IsAbs(path) {
		if _, err := os.Stat(cwd); err != nil {
			tops := []string{claudeWorktree(cwd)}
			if p.tops.top(cwd) == "" {
				tops = append(tops, p.start)
			}
			for _, top := range tops {
				if top == "" || !inside(cwd, []string{top}) {
					continue
				}
				if rel, ok := within(top, path); ok {
					return rel
				}
			}
		}
	}
	return p.tops.relative(cwd, path)
}

func claudeWorktree(dir string) string {
	sep := string(filepath.Separator)
	marker := sep + ".claude" + sep + "worktrees" + sep
	dir = filepath.Clean(dir)
	i := strings.LastIndex(dir+sep, marker)
	if i < 0 {
		return ""
	}
	name, _, _ := strings.Cut(dir[i+len(marker):], sep)
	if name == "" {
		return ""
	}
	return dir[:i+len(marker)+len(name)]
}

func within(top, path string) (string, bool) {
	rel, err := filepath.Rel(top, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

type topLevels map[string]string

func (tops topLevels) relative(cwd, path string) string {
	if cwd == "" || !filepath.IsAbs(path) {
		return path
	}
	if top := tops.top(cwd); top != "" {
		if rel, ok := within(top, path); ok {
			return rel
		}
	}
	return path
}

func (tops topLevels) top(cwd string) string {
	top, ok := tops[cwd]
	if !ok {
		top = gitTopLevel(cwd)
		tops[cwd] = top
	}
	return top
}

func gitTopLevel(dir string) string {
	for dir = filepath.Clean(dir); ; {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
