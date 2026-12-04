package logquery

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/solidtrace/event_store/logquery/parser"
	"github.com/solidtrace/event_store/storage"
)

type Bins struct {
	Size time.Duration
	Key  string
}

func (q *Query) Bins() (Bins, bool) {
	if !q.table || len(q.tail) == 0 || len(q.output) == 0 {
		return Bins{}, false
	}
	last := len(q.tail) - 1
	s, ok := q.tail[last].(summarizeStage)
	if !ok || len(s.by) == 0 || s.by[0].name != q.output[0].name || q.shape.hints[s.by[0].name].bin == 0 {
		return Bins{}, false
	}
	for _, st := range q.tail[:last] {
		switch st.(type) {
		case whereStage, extendStage, projectStage:
		default:
			return Bins{}, false
		}
	}
	size, ok := q.binOfLogTime(s.by[0].x, last)
	if !ok || size <= 0 || size%time.Microsecond != 0 || size != q.shape.hints[s.by[0].name].bin {
		return Bins{}, false
	}
	keyed := *q
	keyed.from, keyed.to = time.Time{}, time.Time{}
	sum := sha256.New()
	for _, part := range []string{q.Where(storage.ClickHouseColumns{}), q.Select(storage.ClickHouseColumns{}), keyed.TableSQL("", 0)} {
		sum.Write([]byte(part))
		sum.Write([]byte{0})
	}
	return Bins{Size: size, Key: hex.EncodeToString(sum.Sum(nil)[:16])}, true
}

func (q *Query) binOfLogTime(x expr, at int) (time.Duration, bool) {
	switch x := x.(type) {
	case columnRef:
		def, before, ok := q.definition(x.name, at)
		if !ok {
			return 0, false
		}
		return q.binOfLogTime(def, before)
	case call:
		if x.fn != "bin" && x.fn != "floor" {
			return 0, false
		}
		size, ok := x.args[1].(literal)
		if !ok || size.Kind != parser.TimespanLiteral || !q.isLogTime(x.args[0], at) {
			return 0, false
		}
		return size.Timespan, true
	}
	return 0, false
}

func (q *Query) isLogTime(x expr, at int) bool {
	switch x := x.(type) {
	case fieldRef:
		return x.builtIn && x.name == "time"
	case columnRef:
		def, before, ok := q.definition(x.name, at)
		return ok && q.isLogTime(def, before)
	}
	return false
}

func (q *Query) definition(name string, at int) (expr, int, bool) {
	for i := at - 1; i >= 0; i-- {
		var columns []namedValue
		extend := false
		switch st := q.tail[i].(type) {
		case extendStage:
			columns, extend = st.columns, true
		case projectStage:
			columns = st.columns
		case summarizeStage:
			columns = st.by
		case distinctStage:
			columns = st.columns
		case countStage:
			return nil, 0, false
		default:
			continue
		}
		for _, col := range columns {
			if col.name == name {
				return col.x, i, true
			}
		}
		if !extend {
			return nil, 0, false
		}
	}
	return nil, 0, false
}
