package models

import "time"

type IngestCount struct {
	ProjectID          uint32
	Second             time.Time
	LogsReceived       int64
	LogsUnreadable     int64
	LogsFiltered       int64
	BytesReceived      int64
	BytesOnWire        int64
	Requests           int64
	RequestsOverloaded int64
	SpansReceived      int64
	SpanBytesReceived  int64
}

func (c *IngestCount) Add(o IngestCount) {
	c.LogsReceived += o.LogsReceived
	c.LogsUnreadable += o.LogsUnreadable
	c.LogsFiltered += o.LogsFiltered
	c.BytesReceived += o.BytesReceived
	c.BytesOnWire += o.BytesOnWire
	c.Requests += o.Requests
	c.RequestsOverloaded += o.RequestsOverloaded
	c.SpansReceived += o.SpansReceived
	c.SpanBytesReceived += o.SpanBytesReceived
}
