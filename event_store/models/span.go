package models

import "time"

type Transaction struct {
	SampleRate float64 `msgpack:"r"`
	Payload    []byte  `msgpack:"p"`
}

const UnparameterisedTransaction = "<unparameterised>"

type Span struct {
	TraceID      string
	SpanID       string
	ParentSpanID string
	SegmentID    string
	IsSegment    bool
	Transaction  string
	Op           string
	Description  string
	Group        string
	Repeats      uint32
	Status       string
	Start        time.Time
	Duration     time.Duration
	SelfTime     time.Duration
	SampleRate   float64

	Environment string
	Release     string
	ServerName  string
	Attributes  map[string]string
}
