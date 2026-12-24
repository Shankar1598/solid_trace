package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Reply is what a subagent answered last.
type Reply struct {
	// Text is empty when the subagent has not answered its last message.
	Text string
	// Last is the time of the last line of the transcript.
	Last time.Time
	// By is the model and the effort of the last answer, or nil when the
	// transcript does not give both.
	By *NotesBy
}

func LastReply(transcript io.Reader) (Reply, error) {
	var r Reply
	err := eachLine(transcript, func(l line) {
		if t, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil && t.After(r.Last) {
			r.Last = t
		}
		var m message
		if json.Unmarshal(l.Message, &m) != nil {
			return
		}
		switch l.Type {
		case "user":
			if _, ok := contentText(m.Content); ok && !l.IsMeta {
				r.Text = ""
			}
		case "assistant":
			// A <synthetic> message is Claude Code's own, such as an API error.
			if m.Model == "<synthetic>" {
				return
			}
			r.By = nil
			if a := modelAlias.FindStringSubmatch(m.Model); a != nil {
				if by, err := ParseNotesBy(a[1] + " " + l.Effort); err == nil {
					r.By = &by
				}
			}
			for _, bl := range blocksOf(m.Content) {
				text := bl.Text
				if bl.Type == "tool_use" && bl.Name == "SubagentHandback" {
					var input struct {
						Message string `json:"message"`
					}
					_ = json.Unmarshal(bl.Input, &input)
					text = input.Message
				}
				if strings.TrimSpace(text) != "" {
					r.Text = text
				}
			}
		}
	})
	return r, err
}

const notesFence = "```json"

// NotesOf is the JSON of the last ```json block of a record writer's reply.
func NotesOf(reply string) (string, error) {
	lines := strings.Split(reply, "\n")
	start, end := -1, -1
	for i, l := range lines {
		switch l = strings.TrimSpace(l); {
		case l == notesFence:
			start, end = i+1, -1
		case l == "```" && start >= 0 && end < 0:
			end = i
		}
	}
	switch {
	case start < 0:
		return "", errors.New("the last reply has no " + notesFence + " block")
	case end < 0:
		return "", errors.New("the last " + notesFence + " block of the last reply has no closing ```")
	}
	notes := strings.Join(lines[start:end], "\n")
	if _, problem := oneJSON([]byte(notes)); problem != "" {
		return "", fmt.Errorf("the last %s block of the last reply: %s", notesFence, problem)
	}
	return notes, nil
}
