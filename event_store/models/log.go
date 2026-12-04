package models

import (
	"encoding/json/jsontext"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
)

type Log struct {
	ID          uuid.UUID  `json:"id" msgpack:"id"`
	Time        time.Time  `json:"time" msgpack:"t"`
	Level       string     `json:"level,omitempty" msgpack:"l,omitempty"`
	Message     string     `json:"message" msgpack:"m"`
	Service     string     `json:"service,omitempty" msgpack:"s,omitempty"`
	Environment string     `json:"environment,omitempty" msgpack:"e,omitempty"`
	TraceID     string     `json:"trace_id,omitempty" msgpack:"ti,omitempty"`
	SpanID      string     `json:"span_id,omitempty" msgpack:"si,omitempty"`
	Attributes  Attributes `json:"attributes" msgpack:"a"`
}

type Attributes struct {
	String map[string]string  `msgpack:"s,omitempty"`
	Number map[string]float64 `msgpack:"n,omitempty"`
	Bool   map[string]bool    `msgpack:"b,omitempty"`
	JSON   map[string]string  `msgpack:"j,omitempty"`
}

func (a Attributes) MarshalJSONTo(enc *jsontext.Encoder) error {
	names := make([]string, 0, len(a.String)+len(a.Number)+len(a.Bool)+len(a.JSON))
	names = slices.AppendSeq(names, maps.Keys(a.String))
	names = slices.AppendSeq(names, maps.Keys(a.Number))
	names = slices.AppendSeq(names, maps.Keys(a.Bool))
	names = slices.AppendSeq(names, maps.Keys(a.JSON))
	slices.Sort(names)

	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, name := range slices.Compact(names) {
		if err := enc.WriteToken(jsontext.String(name)); err != nil {
			return err
		}
		var err error
		if value, ok := a.JSON[name]; ok {
			err = enc.WriteValue(jsontext.Value(value))
		} else if value, ok := a.Bool[name]; ok {
			err = enc.WriteToken(jsontext.Bool(value))
		} else if value, ok := a.Number[name]; ok {
			err = enc.WriteToken(jsontext.Float(value))
		} else {
			err = enc.WriteToken(jsontext.String(a.String[name]))
		}
		if err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndObject)
}
