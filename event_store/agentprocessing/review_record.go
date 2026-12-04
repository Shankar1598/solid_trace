package agentprocessing

import (
	"encoding/json"
	"strings"

	"github.com/solidtrace/event_store/storage"
)

const reviewRecordFence = "```solidtrace-pr-record"

const reviewRecordFolder = "/solidtrace/review-records/"

const reviewRecordVersion = 2

type reviewRecordJSON struct {
	Version  int     `json:"version"`
	PR       *string `json:"pr"`
	Round    uint32  `json:"round"`
	Sessions []struct {
		Title string `json:"title"`
	} `json:"sessions"`
	Findings []struct {
		Outcome string `json:"outcome"`
		FoundBy struct {
			Kind string `json:"kind"`
		} `json:"found_by"`
	} `json:"findings"`
	Confirmations []struct {
		Given *bool `json:"given"`
	} `json:"confirmations"`
}

var missedBy = map[string]bool{"person": true, "agent": true, "test": true}

func reviewRecordOf(body string) *storage.ReviewRecord {
	var parsed reviewRecordJSON
	if json.Unmarshal([]byte(body), &parsed) != nil || parsed.Version != reviewRecordVersion {
		return nil
	}
	r := &storage.ReviewRecord{Round: parsed.Round, Record: body}
	if parsed.PR != nil {
		r.PR = *parsed.PR
	}
	if len(parsed.Sessions) > 0 {
		r.Title = parsed.Sessions[0].Title
	}
	r.Summary.Findings = uint32(len(parsed.Findings))
	for _, f := range parsed.Findings {
		if f.Outcome == "fixed" {
			r.Summary.Fixed++
		}
		if missedBy[f.FoundBy.Kind] {
			r.Summary.Missed++
		}
	}
	for _, c := range parsed.Confirmations {
		if c.Given == nil || !*c.Given {
			r.Summary.NotGiven++
		}
	}
	return r
}

func reviewRecordOfFile(unit storage.AgentFileUnit) *storage.ReviewRecord {
	name, ok := strings.CutPrefix(unit.Path, unit.SessionID.String()+reviewRecordFolder)
	if !ok || !strings.HasSuffix(name, ".json") || strings.Contains(name, "/") || unit.Size > uint64(len(unit.Bytes)) {
		return nil
	}
	r := reviewRecordOf(string(unit.Bytes))
	if r != nil {
		placeRecord(r, unit, 0)
	}
	return r
}

func placeRecord(r *storage.ReviewRecord, unit storage.AgentFileUnit, offset uint64) {
	r.ID, r.SessionID, r.Path, r.Version, r.Offset, r.StoredAt = placeID(unit, offset), unit.SessionID, unit.Path, unit.Version, offset, unit.StoredAt.UTC()
}

func lastReviewRecordBlock(text string) (string, bool) {
	for end := len(text); ; {
		start := strings.LastIndex(text[:end], reviewRecordFence)
		if start < 0 {
			return "", false
		}
		end = start
		if start > 0 && text[start-1] != '\n' {
			continue
		}
		rest := text[start+len(reviewRecordFence):]
		info, body, found := strings.Cut(rest, "\n")
		if !found || strings.TrimSpace(info) != "" {
			continue
		}
		body, _, _ = strings.Cut(body, "\n```")
		return strings.TrimSpace(body), true
	}
}
