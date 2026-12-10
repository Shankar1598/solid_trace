package normalise

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/solidtrace/event_store/models"
)

type Receipt struct {
	At            time.Time
	RetentionDays int
	File          string
}

type Outcome int

const (
	Kept Outcome = iota
	Truncated
	Dropped
)

const (
	maxStringBytes = 64 << 10
	maxNameBytes   = 256
	maxAttributes  = 1000
	maxDepth       = 10
	maxLogBytes    = 1 << 20
	maxAhead       = time.Hour
)

type field int

const (
	timeField field = iota
	level
	message
	service
	environment
	traceID
	spanID
	fieldCount
)

var names = [fieldCount]string{
	timeField:   "time",
	level:       "level",
	message:     "message",
	service:     "service",
	environment: "environment",
	traceID:     "trace_id",
	spanID:      "span_id",
}

func IsField(name string) bool {
	return slices.Contains(names[:], name)
}

type sent struct {
	fields     [fieldCount]json.RawMessage
	attributes map[string]json.RawMessage
}

var jsonAliases = [fieldCount][]string{
	timeField:   {"time", "timestamp", "ts", "@timestamp", "_time"},
	level:       {"level", "severity", "lvl", "log.level"},
	message:     {"message", "msg", "log", "body"},
	service:     {"service", "service.name"},
	environment: {"environment", "env", "deployment.environment"},
	traceID:     {"trace_id", "traceId"},
	spanID:      {"span_id", "spanId"},
}

func JSON(object map[string]json.RawMessage, r Receipt) (models.Log, Outcome) {
	return normaliseObject(object, jsonAliases, r)
}

var ownNames = func() (aliases [fieldCount][]string) {
	for f, name := range names {
		aliases[f] = []string{name}
	}
	return aliases
}()

var transformedJSON = jsonv2.JoinOptions(json.DefaultOptionsV1(), jsontext.EscapeForHTML(false))

func Transformed(object map[string]any, r Receipt) (models.Log, Outcome, error) {
	raw := make(map[string]json.RawMessage, len(object))
	for name, value := range object {
		b, err := jsonv2.Marshal(value, transformedJSON)
		if err != nil {
			return models.Log{}, Dropped, fmt.Errorf("%s can't be stored: %w", name, err)
		}
		raw[name] = b
	}
	log, outcome := normaliseObject(raw, ownNames, r)
	return log, outcome, nil
}

func normaliseObject(object map[string]json.RawMessage, aliases [fieldCount][]string, r Receipt) (models.Log, Outcome) {
	s := sent{attributes: flatten(object)}
	for f, names := range aliases {
		for _, name := range names {
			if raw, ok := s.attributes[name]; ok {
				s.fields[f] = raw
				delete(s.attributes, name)
				break
			}
		}
	}
	return normaliseSent(s, r)
}

type normaliser struct {
	log       models.Log
	truncated bool
}

func normaliseSent(s sent, r Receipt) (models.Log, Outcome) {
	if raw, ok := s.attributes["file"]; ok && r.File != "" {
		delete(s.attributes, "file")
		s.attributes["original.file"] = raw
	}
	var n normaliser
	for _, name := range slices.Sorted(maps.Keys(s.attributes)) {
		n.setAttribute(unreserved(name), s.attributes[name])
	}

	fill := func(f field, parse func(json.RawMessage) (string, bool)) string {
		raw := s.fields[f]
		if raw == nil {
			return ""
		}
		value, ok := parse(raw)
		if !ok {
			n.setAttribute("original."+names[f], raw)
		}
		return n.cut(value)
	}
	n.log.Level = fill(level, parseLevel)
	n.log.Message = fill(message, parseString)
	n.log.Service = fill(service, parseString)
	n.log.Environment = fill(environment, parseString)
	n.log.TraceID = fill(traceID, hexID(32))
	n.log.SpanID = fill(spanID, hexID(16))

	n.log.Time = r.At
	if raw := s.fields[timeField]; raw != nil {
		if t, ok := parseTime(raw); ok && r.InWindow(t) {
			n.log.Time = t
		} else {
			n.setAttribute("original.time", raw)
		}
	}

	n.limitAttributes()
	if r.File != "" {
		setIn(&n.log.Attributes.String, "file", r.File)
	}
	if Size(n.log) > maxLogBytes {
		return models.Log{}, Dropped
	}
	if n.truncated {
		setIn(&n.log.Attributes.Bool, truncatedAttribute, true)
		return n.log, Truncated
	}
	return n.log, Kept
}
