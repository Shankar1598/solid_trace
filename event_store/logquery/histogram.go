package logquery

import (
	"fmt"
	"time"
)

func (q *Query) Histogram(bucket time.Duration) *Query {
	text := fmt.Sprintf("summarize count() by bin(time, %dms), level", bucket.Milliseconds())
	h, err := Compile(text, Bounds{From: q.from, To: q.to}, nil)
	if err != nil {
		panic("logquery: histogram: " + err.Error())
	}
	h.head = q.head
	h.from, h.to = q.from, q.to
	return h
}

func (q *Query) Filters() bool {
	return len(q.head) > 0
}

func AutoBucket(span time.Duration) time.Duration {
	return autoBin(span)
}
