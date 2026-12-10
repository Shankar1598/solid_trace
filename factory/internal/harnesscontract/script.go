package harnesscontract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

type Event struct {
	At   time.Duration
	Data map[string]any
}

type Recording struct {
	Name        string
	Notes       string
	Version     string
	Model       string
	Paths       map[string]string
	Sent        map[string]bool
	Interrupts  map[string]bool
	Events      []Event
	StdinClosed bool
	ExitCode    int
}

const maxSleep = 200 * time.Millisecond

func Script(rec Recording) ([]byte, error) {
	var buf bytes.Buffer
	enc := func(v any) error {
		var line bytes.Buffer
		j := json.NewEncoder(&line)
		j.SetEscapeHTML(false)
		if err := j.Encode(v); err != nil {
			return err
		}
		buf.Write(replacePaths(line.Bytes(), rec.Paths))
		return nil
	}
	source := "recorded by the Harness contract checks (factory/internal/harnesscontract)"
	if rec.Model != "" {
		source += ", model " + rec.Model
	}
	if err := enc(map[string]any{"fake": "about", "stream": rec.Name, "claude_code": rec.Version,
		"source": source, "notes": rec.Notes}); err != nil {
		return nil, err
	}
	inTurn, afterResult := false, false
	var last time.Duration
	taken := map[string]int{}
	for _, ev := range rec.Events {
		e := ev.Data
		echo := e["type"] == "user" && e["isReplay"] == true && rec.Sent[str(e["uuid"])]
		if !echo {
			for _, id := range sentIn(e, rec.Sent) {
				if _, ok := taken[id]; !ok {
					taken[id] = len(taken)
					if err := enc(map[string]any{"fake": "await_message", "echo": false}); err != nil {
						return nil, err
					}
				}
			}
		}
		switch {
		case echo:
			id := str(e["uuid"])
			step := map[string]any{"fake": "await_message"}
			if n, ok := taken[id]; ok {
				step = map[string]any{"fake": "deliver", "message": n}
			} else {
				taken[id] = len(taken)
			}
			if inTurn {
				step["mid_turn"] = true
			}
			if err := enc(step); err != nil {
				return nil, err
			}
			inTurn, afterResult = true, false
			last = ev.At
			continue
		case e["type"] == "control_response":
			resp, _ := e["response"].(map[string]any)
			if rec.Interrupts[str(resp["request_id"])] {
				if err := enc(map[string]any{"fake": "await_interrupt", "eof_code": rec.ExitCode}); err != nil {
					return nil, err
				}
			}
			continue
		}
		if afterResult && ev.At-last > time.Second {
			if err := enc(map[string]any{"fake": "sleep", "ms": min(ev.At-last, maxSleep).Milliseconds()}); err != nil {
				return nil, err
			}
		}
		if err := enc(clean(e, taken)); err != nil {
			return nil, err
		}
		last = ev.At
		switch e["type"] {
		case "assistant":
			inTurn = true
		case "result":
			inTurn, afterResult = false, true
		}
	}
	end := map[string]any{"fake": "exit", "code": rec.ExitCode}
	if rec.StdinClosed {
		end = map[string]any{"fake": "await_message", "eof_code": rec.ExitCode}
	}
	if err := enc(end); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var private = map[string]bool{"signature": true, "credential_expires_at": true,
	"messaging_socket_path": true, "memory_paths": true}

func clean(e map[string]any, taken map[string]int) map[string]any {
	out := rewrite(e, taken).(map[string]any)
	for _, k := range []string{"session_id", "uuid"} {
		if _, ok := out[k]; ok {
			out[k] = ""
		}
	}
	if out["type"] == "system" && out["subtype"] == "init" {
		out["cwd"] = ""
		out["permissionMode"] = ""
		for _, k := range []string{"plugins", "skills", "slash_commands", "terminal_slash_commands"} {
			if _, ok := out[k]; ok {
				out[k] = []any{}
			}
		}
	}
	return out
}

func rewrite(v any, taken map[string]int) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			if !private[k] {
				out[k] = rewrite(x, taken)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = rewrite(x, taken)
		}
		return out
	case string:
		if n, ok := taken[v]; ok {
			return fmt.Sprintf("$message:%d", n)
		}
	}
	return v
}

func sentIn(e map[string]any, sent map[string]bool) []string {
	b, _ := json.Marshal(e)
	s := string(b)
	type at struct {
		id  string
		pos int
	}
	var found []at
	for id := range sent {
		if i := strings.Index(s, id); i >= 0 {
			found = append(found, at{id, i})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].pos < found[j].pos })
	var ids []string
	for _, f := range found {
		ids = append(ids, f.id)
	}
	return ids
}

func replacePaths(b []byte, paths map[string]string) []byte {
	var keys []string
	for k := range paths {
		if k != "" {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	s := string(b)
	for _, k := range keys {
		// A path in JSON text has its "/" as is; Go's encoder does not
		// escape it.
		s = strings.ReplaceAll(s, k, paths[k])
	}
	return []byte(s)
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func (e Event) String() string {
	s := str(e.Data["type"])
	if st := str(e.Data["subtype"]); st != "" {
		s += "/" + st
	}
	return fmt.Sprintf("%6.1fs %s", e.At.Seconds(), s)
}
