package logtransform

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/solidtrace/event_store/ingest/normalise"
	"github.com/solidtrace/event_store/models"
)

func view(log models.Log) map[string]any {
	v := map[string]any{"time": log.Time, "message": log.Message}
	for name, value := range map[string]string{
		"level":       log.Level,
		"service":     log.Service,
		"environment": log.Environment,
		"trace_id":    log.TraceID,
		"span_id":     log.SpanID,
	} {
		if value != "" {
			v[name] = value
		}
	}

	values := attributeValues(log.Attributes)
	objects := make(map[string]bool)
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if !normalise.IsField(name) {
			place(v, objects, name, values[name])
		}
	}
	return v
}

func keptNames(a models.Attributes) []string {
	var names []string
	add := func(name string) {
		if strings.HasPrefix(name, normalise.ReservedPrefix) || normalise.IsField(name) {
			names = append(names, name)
		}
	}
	for name := range a.String {
		add(name)
	}
	for name := range a.Number {
		add(name)
	}
	for name := range a.Bool {
		add(name)
	}
	for name := range a.JSON {
		add(name)
	}
	return names
}

func forget(object map[string]any, name string) {
	delete(object, name)
	keys := strings.Split(name, ".")
	for _, key := range keys[:len(keys)-1] {
		inner, ok := object[key].(map[string]any)
		if !ok {
			return
		}
		object = inner
	}
	delete(object, keys[len(keys)-1])
}

func keep(from models.Attributes, to *models.Attributes, name string) {
	copyValue(from.String, &to.String, name)
	copyValue(from.Number, &to.Number, name)
	copyValue(from.Bool, &to.Bool, name)
	copyValue(from.JSON, &to.JSON, name)
}

func copyValue[V any](from map[string]V, to *map[string]V, name string) {
	value, ok := from[name]
	if !ok {
		return
	}
	if *to == nil {
		*to = make(map[string]V)
	}
	(*to)[name] = value
}

func place(v map[string]any, objects map[string]bool, name string, value any) {
	keys := strings.Split(name, ".")
	if slices.Contains(keys, "") || normalise.IsField(keys[0]) {
		v[name] = value
		return
	}
	object := v
	for i, key := range keys[:len(keys)-1] {
		path := strings.Join(keys[:i+1], ".")
		inner, ok := object[key]
		if !ok {
			made := make(map[string]any)
			object[key] = made
			objects[path] = true
			object = made
			continue
		}
		if !objects[path] {
			v[name] = value
			return
		}
		object = inner.(map[string]any)
	}
	last := keys[len(keys)-1]
	if _, ok := object[last]; ok {
		v[name] = value
		return
	}
	object[last] = value
}

func attributeValues(a models.Attributes) map[string]any {
	values := make(map[string]any, len(a.String)+len(a.Number)+len(a.Bool)+len(a.JSON))
	for name, s := range a.String {
		values[name] = s
	}
	for name, n := range a.Number {
		values[name] = number(n)
	}
	for name, b := range a.Bool {
		values[name] = b
	}
	for name, text := range a.JSON {
		values[name] = fromJSON(text)
	}
	return values
}

const maxExactInteger = 1 << 53

func number(f float64) any {
	if f == math.Trunc(f) && math.Abs(f) <= maxExactInteger {
		return int64(f)
	}
	return f
}

func fromJSON(text string) any {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil {
		return text
	}
	return numbers(value)
}

func numbers(value any) any {
	switch value := value.(type) {
	case json.Number:
		if i, err := value.Int64(); err == nil {
			return i
		}
		f, _ := value.Float64()
		return f
	case []any:
		for i, x := range value {
			value[i] = numbers(x)
		}
	case map[string]any:
		for k, x := range value {
			value[k] = numbers(x)
		}
	}
	return value
}
