package logquery

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/event_store/logquery/parser"
	"github.com/solidtrace/event_store/pkg/chsql"
)

const (
	binSecondsColumn  = "#bin_seconds"
	secondCountColumn = "#second_count"
)

type rateBasis struct {
	bin       time.Duration
	otherTime bool
	logTime   bool
}

func (q *Query) rateBasisOf(s scope, by []namedValue, at int) rateBasis {
	var b rateBasis
	if _, size, ok := q.rateBin(by, at); ok {
		b.bin = size
	} else {
		b.otherTime = slices.ContainsFunc(by, func(col namedValue) bool { return col.x.typ() == timeType })
	}
	if col, ok := s.lookup("time"); ok {
		b.logTime = q.isLogTime(columnRef{name: col.name, t: col.t}, at)
	} else {
		b.logTime = s.logs
	}
	return b
}

func rateArgs(e *parser.CallExpr) error {
	if len(e.Args) != 0 {
		return errorAt(e, "%[1]s takes no arguments; filter with where first, as in where path == \"/\" | summarize %[1]s()", e.Func.Name)
	}
	return nil
}

func (q *Query) rateBin(by []namedValue, at int) (namedValue, time.Duration, bool) {
	for _, col := range by {
		if size, ok := q.binOfLogTime(col.x, at); ok {
			return col, size, true
		}
	}
	return namedValue{}, 0, false
}

func (q *Query) rateColumns(s summarizeStage, at int, f fields) string {
	var columns []string
	if usesAggregate(s.aggregates, "rate") {
		seconds := writeLiteral(Literal{Kind: parser.NumberLiteral, Number: q.to.Sub(q.from).Seconds()})
		if bin, size, ok := q.rateBin(s.by, at); ok {
			start := writeValue(bin.x, f)
			end := fmt.Sprintf("least(%s + %s, %s)", start, writeLiteral(Literal{Kind: parser.TimespanLiteral, Timespan: size}),
				writeLiteral(Literal{Kind: parser.DateTimeLiteral, Time: q.to}))
			begin := fmt.Sprintf("greatest(%s, %s)", start, writeLiteral(Literal{Kind: parser.DateTimeLiteral, Time: q.from}))
			seconds = fmt.Sprintf("(toUnixTimestamp64Micro(%s) - toUnixTimestamp64Micro(%s)) / 1000000", end, begin)
		}
		columns = append(columns, seconds+" AS "+chsql.Identifier(binSecondsColumn))
	}
	if usesAggregate(s.aggregates, "peak_rate") {
		var partition []string
		for _, col := range s.by {
			partition = append(partition, writeValue(col.x, f))
		}
		second := call{fn: "bin", t: timeType, args: []expr{
			fieldRef{name: "time", builtIn: true, t: timeType},
			literal{Literal{Kind: parser.TimespanLiteral, Timespan: time.Second}},
		}}
		partition = append(partition, writeCall(second, f))
		columns = append(columns, "count() OVER (PARTITION BY "+strings.Join(partition, ", ")+") AS "+chsql.Identifier(secondCountColumn))
	}
	return strings.Join(columns, ", ")
}

func usesAggregate(columns []namedValue, fn string) bool {
	for _, col := range columns {
		if hasAggregate(col.x, fn) {
			return true
		}
	}
	return false
}
