package agentprocessing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/ingest/normalise"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/storage"
)

type transcriptLine struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	UUID             string          `json:"uuid"`
	ParentUUID       string          `json:"parentUuid"`
	Timestamp        string          `json:"timestamp"`
	IsSidechain      bool            `json:"isSidechain"`
	IsMeta           bool            `json:"isMeta"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	Level            string          `json:"level"`
	Message          json.RawMessage `json:"message"`
	Content          json.RawMessage `json:"content"`
	Attachment       json.RawMessage `json:"attachment"`
	AiTitle          string          `json:"aiTitle"`
	CustomTitle      string          `json:"customTitle"`
	Origin           *lineOrigin     `json:"origin"`
	// For the Agent tool, Claude Code names the subagent that the call started.
	ToolUseResult json.RawMessage `json:"toolUseResult"`
	Operation     string          `json:"operation"`
	Reason        string          `json:"reason"`
	CommandUUID   string          `json:"commandUuid"`
	TotalCostUSD  *float64        `json:"totalCostUSD"`
	// Claude Code writes it from version 2.1.296.
	Effort string `json:"effort"`
}

type transcriptMessage struct {
	ID      string          `json:"id"`
	Role    string          `json:"role"`
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
	Usage   *messageUsage   `json:"usage"`
}

// Claude Code repeats the usage on each line of the reply.
type messageUsage struct {
	InputTokens              int64  `json:"input_tokens"`
	OutputTokens             int64  `json:"output_tokens"`
	CacheReadInputTokens     int64  `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64  `json:"cache_creation_input_tokens"`
	Speed                    string `json:"speed"`
	CacheCreation            *struct {
		Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

func (u messageUsage) tokens() tokens {
	t := tokens{input: u.InputTokens, output: u.OutputTokens, cacheRead: u.CacheReadInputTokens, speed: u.Speed}
	if c := u.CacheCreation; c != nil && c.Ephemeral5m+c.Ephemeral1h == u.CacheCreationInputTokens {
		t.cacheWrite5m, t.cacheWrite1h = c.Ephemeral5m, c.Ephemeral1h
	} else {
		t.cacheWrite5m = u.CacheCreationInputTokens
	}
	return t
}

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	ToolUseID string          `json:"tool_use_id"`
	Input     json.RawMessage `json:"input"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type attachment struct {
	Type        string          `json:"type"`
	Prompt      json.RawMessage `json:"prompt"`
	SourceUUID  string          `json:"source_uuid"`
	CommandMode string          `json:"commandMode"`
	IsMeta      bool            `json:"isMeta"`
	Origin      *lineOrigin     `json:"origin"`
}

// Claude Code writes "human" for a person, "task-notification" for the end
// of a background task, "peer" for a subagent's hand-back. Older versions do
// not write it.
type lineOrigin struct {
	Kind string `json:"kind"`
}

func fromAnotherOrigin(o *lineOrigin) bool {
	return o != nil && o.Kind != "" && o.Kind != "human"
}

const taskNotification = "<task-notification>"

const (
	rolePerson    = "person"
	roleNotPerson = "not from a person"
)

const (
	kindInterruption  = "user/interruption"
	kindCommandOutput = "user/command_output"
)

// Claude Code writes assistant lines of its own with this model, as for an
// API error: they are not replies of the agent.
const syntheticModel = "<synthetic>"

type lineFacts struct {
	messageID, model string
	usage            *messageUsage
	queued           string
	delivered        string
	deliveredAt      json.RawMessage
	costState        *float64
	titleKind        uint8
	title            string
	step             storage.CurrentStep
	reviewRecord     *storage.ReviewRecord
}

type parsedLine struct {
	unit   int
	offset uint64
	length int
	object map[string]json.RawMessage
	facts  lineFacts
}

var agentLogIDs = uuid.MustParse("5b0f3c1e-8f53-4d0e-9a52-6c1d2b7e4a90")

func placeID(unit storage.AgentFileUnit, offset uint64) uuid.UUID {
	return uuid.NewSHA1(agentLogIDs, fmt.Appendf(nil, "%s/%d/%d/%s", unit.SessionID, unit.Version, offset, unit.Path))
}

func parseUnits(units []storage.AgentFileUnit, retentionDays int, state parseState) ([][]models.Log, []storage.AgentSessionDay, []storage.ReviewRecord, parseState) {
	state = state.clone()
	totals := newSessionTotals(units)
	var lines []parsedLine
	lastLineOfReply := map[string]int{}
	var records []storage.ReviewRecord
	for i, unit := range units {
		if r := reviewRecordOfFile(unit); r != nil {
			records = append(records, *r)
		}
		if !strings.HasSuffix(unit.Path, ".jsonl") {
			continue
		}
		file := fmt.Sprintf("%s/%d/%s", unit.SessionID, unit.Version, unit.Path)
		calls := state.Calls[file]
		subagent := isSubagentFile(unit.Path)
		data := unit.Bytes
		for start := 0; start < len(data); {
			end := bytes.IndexByte(data[start:], '\n')
			if end < 0 {
				end = len(data)
			} else {
				end += start
			}
			raw := data[start:end]
			line := parsedLine{unit: i, offset: unit.Offset + uint64(start), length: len(raw)}
			start = end + 1
			if len(bytes.TrimSpace(raw)) == 0 {
				continue
			}
			line.object, line.facts = lineObject(raw, &calls, subagent)
			if f := line.facts; f.usage != nil && f.messageID != "" {
				lastLineOfReply[file+"/"+f.messageID] = len(lines)
			}
			if f := line.facts; f.delivered != "" {
				state.addDelivery(unit.SessionID.String()+"/"+f.delivered, f.deliveredAt, unit.StoredAt)
			}
			lines = append(lines, line)
		}
		state.setCalls(file, calls, unit.StoredAt)
	}

	logs := make([][]models.Log, len(units))
	var delivered []string
	var previous json.RawMessage
	for i, line := range lines {
		unit := units[line.unit]
		receipt := normalise.Receipt{At: unit.StoredAt.UTC(), RetentionDays: retentionDays}
		if i == 0 || lines[i-1].unit != line.unit {
			previous = json.RawMessage(strconv.Quote(receipt.At.Format(time.RFC3339Nano)))
		}
		object, f := line.object, line.facts
		file := fmt.Sprintf("%s/%d/%s", unit.SessionID, unit.Version, unit.Path)
		if f.usage != nil && f.messageID == "" {
			t := f.usage.tokens()
			cost, hasCost := estimatedCost(f.model, t)
			addTokens(object, t, cost, hasCost)
		} else if f.usage != nil && lastLineOfReply[file+"/"+f.messageID] == i {
			state.addReply(object, file, f, unit.StoredAt)
		}
		if f.queued != "" {
			message := unit.SessionID.String() + "/" + f.queued
			if d, ok := state.Deliveries[message]; ok {
				object["time"] = d.At
				delivered = append(delivered, message)
			}
		}
		_, timed := object["time"]
		if timed {
			previous = object["time"]
		} else {
			object["time"] = previous
		}
		totals.addLine(unit, line.offset+uint64(line.length), object, timed, f, receipt)
		keepOnStoredDay(object, receipt.At)
		addSource(object, unit, line.offset, line.length)
		id := placeID(unit, line.offset)
		if r := f.reviewRecord; r != nil {
			placeRecord(r, unit, line.offset)
			records = append(records, *r)
		}
		log, outcome := normalise.JSON(object, receipt)
		if outcome == normalise.Dropped {
			continue
		}
		log.ID = id
		logs[line.unit] = append(logs[line.unit], log)
	}
	for _, message := range delivered {
		delete(state.Deliveries, message)
	}
	state.dropOld()
	return logs, totals.days(), records, state
}

var isSubagentFile = storage.IsSubagentFile

func addTokens(object map[string]json.RawMessage, t tokens, cost float64, hasCost bool) {
	number := func(n int64) json.RawMessage { return json.RawMessage(strconv.FormatInt(n, 10)) }
	object["agent.tokens.input"] = number(t.input)
	object["agent.tokens.output"] = number(t.output)
	object["agent.tokens.cache_read"] = number(t.cacheRead)
	object["agent.tokens.cache_write"] = number(t.cacheWrite5m + t.cacheWrite1h)
	if hasCost {
		object["agent.cost_usd"] = json.RawMessage(strconv.FormatFloat(cost, 'g', -1, 64))
	}
}

func keepOnStoredDay(object map[string]json.RawMessage, storedAt time.Time) {
	raw, ok := object["time"]
	if !ok {
		return
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return
	}
	if t.UTC().Format(time.DateOnly) == storedAt.UTC().Format(time.DateOnly) {
		return
	}
	delete(object, "time")
	object["original.time"] = raw
}

func lineObject(raw []byte, calls *openCalls, subagent bool) (map[string]json.RawMessage, lineFacts) {
	object := map[string]json.RawMessage{}
	var facts lineFacts
	var line transcriptLine
	if err := json.Unmarshal(raw, &line); err != nil {
		object["message"] = quote(string(raw))
		object["agent.line"] = quote("unreadable")
		return object, facts
	}
	set := func(name, value string) {
		if value != "" {
			object[name] = quote(value)
		}
	}
	if line.Timestamp != "" {
		object["time"] = quote(line.Timestamp)
	}
	set("agent.uuid", line.UUID)
	set("agent.parent_uuid", line.ParentUUID)
	if line.IsSidechain {
		object["agent.sidechain"] = json.RawMessage("true")
	}
	kind := line.Type
	if line.Subtype != "" {
		kind += "/" + line.Subtype
	}
	var text strings.Builder
	role, level := "", ""
	switch line.Type {
	case "assistant", "user":
		role = line.Type
		if line.Type == "user" {
			role = rolePerson
			if line.IsMeta || line.IsCompactSummary || line.IsSidechain || subagent {
				role = roleNotPerson
			}
		}
		if line.Type == "user" && fromAnotherOrigin(line.Origin) {
			role = roleNotPerson
		}
		var msg transcriptMessage
		if s, ok := stringValue(line.Message); ok {
			text.WriteString(s)
		} else if json.Unmarshal(line.Message, &msg) == nil {
			set("agent.message_id", msg.ID)
			set("agent.model", msg.Model)
			if line.Type == "assistant" {
				set("agent.effort", line.Effort)
			}
			if line.Type == "assistant" && msg.Usage != nil && msg.Model != syntheticModel {
				facts.messageID, facts.model, facts.usage = msg.ID, msg.Model, msg.Usage
			}
			s, blocks := contentOf(msg.Content)
			text.WriteString(s)
			var recordBodies []string
			if role == rolePerson && strings.HasPrefix(s, taskNotification) {
				role = roleNotPerson
			}
			for i, b := range blocks {
				if i > 0 || s != "" {
					text.WriteByte('\n')
				}
				switch b.Type {
				case "text":
					text.WriteString(b.Text)
					if line.Type == "assistant" && msg.Model != syntheticModel && strings.TrimSpace(b.Text) != "" {
						facts.step.AgentText = oneLine(b.Text, maxStepRunes)
					}
					if body, ok := lastReviewRecordBlock(b.Text); ok {
						recordBodies = append(recordBodies, body)
					}
				case "thinking":
					// Claude Code can keep a thinking block with no text.
					if b.Thinking == "" {
						text.WriteString("[thinking]")
					}
					text.WriteString(b.Thinking)
				case "tool_use", "server_tool_use":
					text.WriteString(b.Name)
					text.WriteByte(' ')
					text.Write(b.Input)
					set("agent.tool_name", b.Name)
					set("agent.tool_use_id", b.ID)
					calls.add(b.ID, b.Name)
					facts.step.ToolName, facts.step.ToolDescription = oneLine(b.Name, maxStepRunes), toolDescription(b.Input)
				case "tool_result":
					role = "tool"
					rs, rb := contentOf(b.Content)
					text.WriteString(rs)
					for _, x := range rb {
						if x.Type == "text" {
							text.WriteString(x.Text)
						} else {
							text.WriteString("[" + x.Type + "]")
						}
					}
					set("agent.tool_use_id", b.ToolUseID)
					set("agent.tool_name", calls.take(b.ToolUseID))
					set("agent.subagent_id", subagentOf(line.ToolUseResult))
					if b.IsError {
						level = "error"
					}
				default:
					text.WriteString("[" + b.Type + "]")
				}
				if i == 0 {
					kind = line.Type + "/" + b.Type
				}
			}
			if line.Type == "assistant" && !subagent && !line.IsSidechain && len(recordBodies) > 0 {
				facts.reviewRecord = reviewRecordOf(recordBodies[len(recordBodies)-1])
			}
		}
	case "attachment":
		var a attachment
		if json.Unmarshal(line.Attachment, &a) == nil {
			kind = "attachment/" + a.Type
			if a.Type == "queued_command" {
				// A message that was queued while the agent worked: a
				// person's message, at the time of its delivery. Claude
				// Code also queues the notice of a background task's end
				// and a subagent's hand-back in this way.
				s := promptText(a.Prompt)
				text.WriteString(s)
				role = rolePerson
				if line.IsSidechain || subagent || a.IsMeta || a.CommandMode == "task-notification" ||
					fromAnotherOrigin(a.Origin) || fromAnotherOrigin(line.Origin) || strings.HasPrefix(s, taskNotification) {
					role = roleNotPerson
				}
				set("agent.source_uuid", a.SourceUUID)
				facts.queued = a.SourceUUID
			}
		}
	case "queue-operation":
		if line.Operation == "remove" && line.Reason == "absorbed_mid_turn" && line.CommandUUID != "" && line.Timestamp != "" {
			facts.delivered, facts.deliveredAt = line.CommandUUID, quote(line.Timestamp)
		}
	case "cost-state":
		facts.costState = line.TotalCostUSD
	case "system":
		role = "system"
		s, _ := contentOf(line.Content)
		text.WriteString(s)
		if line.Level == "error" {
			level = "error"
		}
	case "ai-title":
		text.WriteString(line.AiTitle)
		facts.titleKind, facts.title = storage.AgentTitleAI, oneLine(line.AiTitle, maxTitleRunes)
	case "custom-title":
		text.WriteString(line.CustomTitle)
		facts.titleKind, facts.title = storage.AgentTitleCustom, oneLine(line.CustomTitle, maxTitleRunes)
	}
	if role == rolePerson && isCommandOutput(text.String()) {
		// Claude Code writes the output of a slash command or a shell
		// command as a user line: the output is Claude Code's, not the
		// person's.
		role = roleNotPerson
		facts.step.LastLineKind = kindCommandOutput
	}
	if role == rolePerson {
		message := runTask(text.String())
		facts.titleKind, facts.title = storage.AgentTitleFirstMessage, personText(message, maxFirstMessageRunes)
		if isInterruption(message) {
			facts.step.LastLineKind = kindInterruption
		} else {
			facts.step.PersonMessage = personText(message, maxStepRunes)
		}
	}
	if text.Len() == 0 && role == "" {
		text.WriteString("[" + kind + "]")
	}
	if level == "" {
		level = "info"
	}
	set("agent.line", kind)
	set("agent.role", role)
	set("level", level)
	object["message"] = quote(text.String())
	return object, facts
}

const (
	maxTitleRunes        = 200
	maxFirstMessageRunes = 80
	maxStepRunes         = 200
)

func personText(text string, limit int) string {
	if command, ok := tagText(text, "command-name"); ok {
		args, _ := tagText(text, "command-args")
		return oneLine(command+" "+withoutFactoryNote(args), limit)
	}
	if command, ok := tagText(text, "bash-input"); ok {
		return oneLine("! "+command, limit)
	}
	if isCommandOutput(text) {
		return ""
	}
	text = strings.NewReplacer("<system-reminder>", "", "</system-reminder>", "").Replace(text)
	return oneLine(text, limit)
}

func toolDescription(input json.RawMessage) string {
	var i struct {
		Description json.RawMessage `json:"description"`
	}
	_ = json.Unmarshal(input, &i)
	return oneLine(stringOf(i.Description), maxStepRunes)
}

func isCommandOutput(text string) bool {
	for _, name := range []string{"local-command-stdout", "local-command-stderr", "bash-stdout", "bash-stderr"} {
		if _, ok := tagText(text, name); ok {
			return true
		}
	}
	return false
}

var factoryNoteStarts = []string{
	"A message from the factory: the machine of this Run's last Execution ",
	"A message from the factory: the wrapper of this Run's last Execution ",
	"A message from the factory: the take-over of this Run by ",
}

// runTask is the task of a Run's first message, with no note of the
// factory. Since v0.33.0 the wrapper puts the factory's commands in the
// system prompt, and the first message is the task, with a note of the
// factory after it when the Run's last Execution was lost. A wrapper from
// before put the commands, then "The task:", before the task: an older
// Agent session has that form. In a slash command, the note is in the
// command's arguments, and personText removes it there.
func runTask(text string) string {
	for _, start := range factoryNoteStarts {
		if strings.HasPrefix(text, start) {
			return ""
		}
	}
	if strings.HasPrefix(text, "You work in a SolidTrace factory Run.") {
		_, task, ok := strings.Cut(text, "\nThe task:\n\n")
		if !ok {
			return text
		}
		text = task
	}
	if _, ok := tagText(text, "command-name"); ok {
		return text
	}
	return withoutFactoryNote(text)
}

func withoutFactoryNote(text string) string {
	for _, start := range factoryNoteStarts {
		if i := strings.LastIndex(text, "\n\n"+start); i >= 0 {
			text = text[:i]
		}
	}
	return text
}

func isInterruption(text string) bool {
	text = strings.TrimSpace(text)
	return strings.HasPrefix(text, "[Request interrupted by user") && strings.HasSuffix(text, "]")
}

func tagText(text, name string) (string, bool) {
	_, after, ok := strings.Cut(text, "<"+name+">")
	if !ok {
		return "", false
	}
	inside, _, ok := strings.Cut(after, "</"+name+">")
	return strings.TrimSpace(inside), ok
}

func oneLine(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

func addSource(object map[string]json.RawMessage, unit storage.AgentFileUnit, offset uint64, length int) {
	object["service"] = quote(unit.Session.Repository)
	object["file"] = quote(unit.Path)
	object["agent.session_id"] = quote(unit.SessionID.String())
	object["agent.raw.version"] = json.RawMessage(strconv.FormatUint(uint64(unit.Version), 10))
	object["agent.raw.offset"] = json.RawMessage(strconv.FormatUint(offset, 10))
	object["agent.raw.bytes"] = json.RawMessage(strconv.Itoa(length))
	if unit.Session.RunID != "" {
		object["factory.project"] = quote(unit.Session.Project)
		object["repository"] = quote(unit.Session.Repository)
		object["folder"] = quote(unit.Session.Folder)
	}
}

func subagentOf(result json.RawMessage) string {
	var r struct {
		AgentID string `json:"agentId"`
	}
	if len(result) == 0 || result[0] != '{' || json.Unmarshal(result, &r) != nil {
		return ""
	}
	return r.AgentID
}

func contentOf(raw json.RawMessage) (string, []contentBlock) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", nil
	}
	switch raw[0] {
	case '"':
		s, _ := stringValue(raw)
		return s, nil
	case '[':
		var blocks []contentBlock
		_ = json.Unmarshal(raw, &blocks)
		return "", blocks
	}
	return "", nil
}

func promptText(raw json.RawMessage) string {
	s, blocks := contentOf(raw)
	texts := []string{}
	if s != "" {
		texts = append(texts, s)
	}
	for _, b := range blocks {
		if b.Type == "text" {
			texts = append(texts, b.Text)
		} else {
			texts = append(texts, "["+b.Type+"]")
		}
	}
	return strings.Join(texts, "\n")
}

func stringValue(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var s string
	return s, json.Unmarshal(raw, &s) == nil
}

func quote(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}
