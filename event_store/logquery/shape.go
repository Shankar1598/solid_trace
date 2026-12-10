package logquery

import (
	"maps"
	"time"

	"github.com/solidtrace/event_store/logquery/parser"
)

type shape struct {
	hints    map[string]hint
	fillGaps bool
}

type hint struct {
	agg string
	bin time.Duration
}

func shapeOf(tail []stage, output []namedValue) shape {
	last := -1
	for i, st := range tail {
		if _, ok := st.(summarizeStage); ok {
			last = i
		}
	}
	var s shape
	for i, st := range tail {
		bins := i < last
		switch st := st.(type) {
		case summarizeStage:
			s = summarized(st, s.hints)
		case projectStage:
			s.hints = renamed(st.columns, s.hints, nil, bins)
		case extendStage:
			s.hints = renamed(st.columns, s.hints, s.hints, bins)
		case distinctStage:
			s.hints = renamed(st.columns, s.hints, nil, bins)
			s.fillGaps = false
		case whereStage, takeStage, topStage:
			s.fillGaps = false
		case countStage:
			s = shape{}
		}
	}
	axis := false
	for _, col := range output {
		h := s.hints[col.name]
		if h.bin == 0 {
			continue
		}
		if axis {
			h.bin = 0
			s.hints[col.name] = h
		}
		axis = true
	}
	s.fillGaps = s.fillGaps && axis
	return s
}

func summarized(st summarizeStage, before map[string]hint) shape {
	hints := map[string]hint{}
	for _, col := range st.by {
		if size, ok := timeBin(col.x, before); ok {
			hints[col.name] = hint{bin: size}
			break
		}
	}
	for _, col := range st.aggregates {
		if a, ok := col.x.(aggregate); ok {
			hints[col.name] = hint{agg: a.fn}
		}
	}
	return shape{hints: hints, fillGaps: true}
}

func timeBin(x expr, hints map[string]hint) (time.Duration, bool) {
	switch x := x.(type) {
	case call:
		if (x.fn != "bin" && x.fn != "floor") || x.args[0].typ() != timeType {
			return 0, false
		}
		size, ok := x.args[1].(literal)
		if !ok || size.Kind != parser.TimespanLiteral {
			return 0, false
		}
		if held, ok := timeBin(x.args[0], hints); ok && held%size.Timespan == 0 {
			return held, true
		}
		return size.Timespan, true
	case columnRef:
		h := hints[x.name]
		return h.bin, h.bin > 0
	}
	return 0, false
}

func renamed(columns []namedValue, hints, kept map[string]hint, bins bool) map[string]hint {
	after := maps.Clone(kept)
	if after == nil {
		after = map[string]hint{}
	}
	for _, col := range columns {
		delete(after, col.name)
		if ref, ok := col.x.(columnRef); ok {
			if h, ok := hints[ref.name]; ok {
				after[col.name] = h
			}
		} else if size, ok := timeBin(col.x, hints); ok && bins {
			after[col.name] = hint{bin: size}
		}
	}
	return after
}
