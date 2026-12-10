package agentprocessing

import (
	"bytes"
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/ingest/normalise"
	"github.com/solidtrace/event_store/storage"
)

type sessionTotals struct {
	rows map[sessionDayKey]*sessionDay
}

type sessionDayKey struct {
	session uuid.UUID
	day     time.Time
	path    string
	version uint32
}

type sessionDay struct {
	storage.AgentSessionDay
	hasTime                 bool
	storedFirst, storedLast time.Time
}

func newSessionTotals(units []storage.AgentFileUnit) *sessionTotals {
	t := &sessionTotals{rows: map[sessionDayKey]*sessionDay{}}
	for _, unit := range units {
		row := t.row(unit)
		if unit.Offset == 0 {
			row.HasStart = true
		}
		row.Flags |= unit.Flags
		row.TaskList = max(row.TaskList, taskListOfFile(unit))
		row.Session.ParentSessionID = max(row.Session.ParentSessionID, unit.Session.ParentSessionID)
		stored := unit.StoredAt.UTC()
		if row.storedFirst.IsZero() || stored.Before(row.storedFirst) {
			row.storedFirst = stored
		}
		if stored.After(row.storedLast) {
			row.storedLast = stored
		}
	}
	return t
}

func (t *sessionTotals) row(unit storage.AgentFileUnit) *sessionDay {
	key := sessionDayKey{session: unit.SessionID, day: storage.LogDay(unit.StoredAt), path: unit.Path, version: unit.Version}
	row, ok := t.rows[key]
	if !ok {
		row = &sessionDay{AgentSessionDay: storage.AgentSessionDay{
			SessionID: unit.SessionID, Day: key.day, Path: unit.Path, Version: unit.Version, Session: unit.Session,
		}}
		t.rows[key] = row
	}
	return row
}

func (t *sessionTotals) addLine(unit storage.AgentFileUnit, end uint64, object map[string]json.RawMessage, timed bool, f lineFacts, receipt normalise.Receipt) {
	row := t.row(unit)
	if at, ok := timeOf(object["time"]); timed {
		if !ok || !receipt.InWindow(at) {
			at = receipt.At
		}
		if !row.hasTime || at.Before(row.First) {
			row.First = at
		}
		if !row.hasTime || at.After(row.Last) {
			row.Last = at
		}
		row.hasTime = true
	}

	role, line := stringOf(object["agent.role"]), stringOf(object["agent.line"])
	if role == rolePerson {
		row.PersonMessages++
		if strings.HasPrefix(line, "user") {
			row.Turns++
		}
	}
	if line == "assistant/tool_use" || line == "assistant/server_tool_use" {
		row.ToolCalls++
	}
	if _, ok := object["agent.tokens.output"]; ok {
		row.Input += uintOf(object["agent.tokens.input"])
		row.Output += uintOf(object["agent.tokens.output"])
		row.CacheRead += uintOf(object["agent.tokens.cache_read"])
		row.CacheWrite += uintOf(object["agent.tokens.cache_write"])
		row.Replies++
		if cost, ok := object["agent.cost_usd"]; ok {
			var c float64
			_ = json.Unmarshal(cost, &c)
			row.PriceCost += c
		} else {
			row.UnpricedReplies++
		}
		if end > row.LastReplyEnd {
			row.LastReplyEnd, row.LastModel, row.LastEffort = end, stringOf(object["agent.model"]), stringOf(object["agent.effort"])
		}
	}
	if f.costState != nil && end > row.LastCostStateEnd {
		row.LastCostStateEnd, row.TotalCostUSD = end, *f.costState
	}
	if f.title != "" && storage.IsMainTranscript(unit.Path) {
		title := storage.AgentTitle{Kind: f.titleKind, Order: end, Text: f.title}
		if f.titleKind == storage.AgentTitleFirstMessage {
			title.Order = math.MaxUint64 - end
		}
		firstUnknown := f.titleKind == storage.AgentTitleFirstMessage && !row.HasStart
		if !firstUnknown && title.After(row.Title) {
			row.Title = title
		}
	}
	if _, sidechain := object["agent.sidechain"]; !sidechain && storage.IsMainTranscript(unit.Path) {
		step := f.step
		if !timed {
			step.LastLineKind = ""
		} else if step.LastLineKind == "" {
			step.LastLineKind = oneLine(line, maxStepRunes)
		}
		row.addStep(end, step)
	}
}

func (d *sessionDay) addStep(end uint64, step storage.CurrentStep) {
	last, ends := &d.CurrentStep, &d.CurrentStepEnds
	if step.PersonMessage != "" && end > ends.PersonMessage {
		ends.PersonMessage, last.PersonMessage = end, step.PersonMessage
	}
	if step.AgentText != "" && end > ends.AgentText {
		ends.AgentText, last.AgentText = end, step.AgentText
	}
	if step.ToolName != "" && end > ends.ToolCall {
		ends.ToolCall, last.ToolName, last.ToolDescription = end, step.ToolName, step.ToolDescription
	}
	if step.LastLineKind != "" && end > ends.LastLineKind {
		ends.LastLineKind, last.LastLineKind = end, step.LastLineKind
	}
}

func (t *sessionTotals) days() []storage.AgentSessionDay {
	keys := make([]sessionDayKey, 0, len(t.rows))
	for key := range t.rows {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b sessionDayKey) int {
		if c := bytes.Compare(a.session[:], b.session[:]); c != 0 {
			return c
		}
		if c := a.day.Compare(b.day); c != 0 {
			return c
		}
		if c := strings.Compare(a.path, b.path); c != 0 {
			return c
		}
		return cmp.Compare(a.version, b.version)
	})
	days := make([]storage.AgentSessionDay, len(keys))
	for i, key := range keys {
		row := t.rows[key]
		switch {
		case row.hasTime:
		case strings.HasSuffix(row.Path, ".jsonl"):
			row.First, row.Last = row.storedFirst, storage.NoActivity
		default:
			row.First, row.Last = row.storedFirst, row.storedLast
		}
		days[i] = row.AgentSessionDay
	}
	return days
}

func timeOf(raw json.RawMessage) (time.Time, bool) {
	s := stringOf(raw)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return t.UTC(), err == nil
}

func stringOf(raw json.RawMessage) string {
	s, _ := stringValue(raw)
	return s
}

func uintOf(raw json.RawMessage) uint64 {
	var n int64
	if json.Unmarshal(raw, &n) != nil || n < 0 {
		return 0
	}
	return uint64(n)
}
