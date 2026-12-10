package normalise

import (
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	"maps"
	"math"
	"strconv"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/solidtrace/event_store/models"
)

var otlpLevels = [...]string{"trace", "debug", "info", "warn", "error", "fatal"}

var otlpAliases = [fieldCount][]string{
	service:     {"service.name"},
	environment: {"deployment.environment.name", "deployment.environment"},
}

func OTLP(resource pcommon.Resource, scope pcommon.InstrumentationScope, record plog.LogRecord, r Receipt) (models.Log, Outcome) {
	recordAttributes := flatten(members(record.Attributes()))
	if name := record.EventName(); name != "" {
		recordAttributes["event.name"] = quote(name)
	}
	s := otlpSent(resource, scope, recordAttributes, nil)

	t := record.Timestamp()
	if t == 0 {
		t = record.ObservedTimestamp()
	}
	if t != 0 {
		s.fields[timeField] = strconv.AppendUint(nil, uint64(t), 10)
	}
	switch number := record.SeverityNumber(); {
	case number >= 1 && number <= 24:
		s.fields[level] = quote(otlpLevels[(number-1)/4])
	case record.SeverityText() != "":
		s.fields[level] = quote(record.SeverityText())
	case number != 0:
		s.fields[level] = strconv.AppendInt(nil, int64(number), 10)
	}
	switch body := record.Body(); body.Type() {
	case pcommon.ValueTypeEmpty:
	case pcommon.ValueTypeBytes:
		s.attributes["original.message"] = appendValue(nil, body)
	default:
		s.fields[message] = appendValue(nil, body)
	}
	if id := record.TraceID(); !id.IsEmpty() {
		s.fields[traceID] = quote(id.String())
	}
	if id := record.SpanID(); !id.IsEmpty() {
		s.fields[spanID] = quote(id.String())
	}
	return normaliseSent(s, r)
}

func otlpSent(resource pcommon.Resource, scope pcommon.InstrumentationScope, own map[string]json.RawMessage, ours []string) sent {
	scopeAttributes := flatten(members(scope.Attributes()))
	if name := scope.Name(); name != "" {
		scopeAttributes["otel.scope.name"] = quote(name)
	}
	if version := scope.Version(); version != "" {
		scopeAttributes["otel.scope.version"] = quote(version)
	}

	s := sent{attributes: flatten(members(resource.Attributes()))}
	maps.Copy(s.attributes, scopeAttributes)
	maps.Copy(s.attributes, own)

	for _, reserved := range [...][]string{names[:], ours} {
		for _, name := range reserved {
			if raw, ok := s.attributes[name]; ok {
				delete(s.attributes, name)
				s.attributes["original."+name] = raw
			}
		}
	}
	layers := [...]map[string]json.RawMessage{own, scopeAttributes, s.attributes}
	for f, aliases := range otlpAliases {
	search:
		for _, layer := range layers {
			for _, name := range aliases {
				if _, ok := layer[name]; ok {
					s.fields[f] = s.attributes[name]
					delete(s.attributes, name)
					break search
				}
			}
		}
	}
	return s
}

func members(m pcommon.Map) map[string]json.RawMessage {
	object := make(map[string]json.RawMessage, m.Len())
	for name, value := range m.All() {
		object[name] = appendValue(nil, value)
	}
	return object
}

func appendValue(b []byte, v pcommon.Value) []byte {
	switch v.Type() {
	case pcommon.ValueTypeStr:
		b, _ = jsontext.AppendQuote(b, v.Str())
	case pcommon.ValueTypeInt:
		b = strconv.AppendInt(b, v.Int(), 10)
	case pcommon.ValueTypeDouble:
		b = appendDouble(b, v.Double())
	case pcommon.ValueTypeBool:
		b = strconv.AppendBool(b, v.Bool())
	case pcommon.ValueTypeBytes:
		b = append(b, '"')
		b = base64.StdEncoding.AppendEncode(b, v.Bytes().AsRaw())
		b = append(b, '"')
	case pcommon.ValueTypeSlice:
		b = append(b, '[')
		for i, item := range v.Slice().All() {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendValue(b, item)
		}
		b = append(b, ']')
	case pcommon.ValueTypeMap:
		b = append(b, '{')
		first := true
		for name, item := range v.Map().All() {
			if !first {
				b = append(b, ',')
			}
			first = false
			b, _ = jsontext.AppendQuote(b, name)
			b = append(b, ':')
			b = appendValue(b, item)
		}
		b = append(b, '}')
	default:
		b = append(b, "null"...)
	}
	return b
}

func appendDouble(b []byte, d float64) []byte {
	if math.IsNaN(d) || math.IsInf(d, 0) {
		b, _ = jsontext.AppendQuote(b, strconv.FormatFloat(d, 'g', -1, 64))
		return b
	}
	return strconv.AppendFloat(b, d, 'g', -1, 64)
}

func quote(s string) json.RawMessage {
	b, _ := jsontext.AppendQuote(nil, s)
	return b
}
