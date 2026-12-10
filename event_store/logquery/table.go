package logquery

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/solidtrace/event_store/pkg/chsql"
	"github.com/solidtrace/event_store/storage"
)

func readColumn(t storage.AttributeType, key string) string {
	return "@" + string(t) + ":" + key
}

type tailFields struct{ rel string }

func (f tailFields) Column(name string) string {
	return f.rel + "." + chsql.Identifier(name)
}

func (f tailFields) BuiltIn(name string) string {
	return f.Column(name)
}

func (f tailFields) Attribute(t storage.AttributeType, key string) string {
	return f.Column(readColumn(t, key))
}

func tailOn(rel string) fields {
	return tailFields{rel: rel}
}

func (q *Query) Select(cols Columns) string {
	list := []string{cols.BuiltIn("id")}
	for _, name := range builtInOrder {
		list = append(list, cols.BuiltIn(name))
	}
	for _, k := range q.reads {
		list = append(list, cols.Attribute(k.t, k.key)+" AS "+chsql.Identifier(readColumn(k.t, k.key)))
	}
	return strings.Join(list, ", ")
}

const orderColumn = "#order"

const (
	sourceRelation = "matched"
	takenRelation  = "taken"
)

func (q *Query) TableSQL(logs string, limit int) string {
	c := &chain{prev: sourceRelation, isLogs: true}
	ctes := []string{sourceRelation + " AS (\n" + logs + "\n)"}
	q.writeTail(c, tailOn)
	for _, cte := range c.ctes {
		ctes = append(ctes, cte.name+" AS ("+cte.sql+")")
	}
	last := tailOn(c.prev)
	return fmt.Sprintf("WITH %s\nSELECT %s FROM %s ORDER BY %s LIMIT %d",
		strings.Join(ctes, ",\n"), selectList(q.output, last), c.prev, c.order(last), limit)
}

type chain struct {
	ctes            []cte
	prev            string
	ordered, isLogs bool
}

type cte struct {
	name, sql string
}

func (c *chain) add(format string, args ...any) {
	name := fmt.Sprintf("stage%d", len(c.ctes)+1)
	c.ctes = append(c.ctes, cte{name: name, sql: fmt.Sprintf(format, args...)})
	c.prev = name
}

func (c *chain) order(f fields) string {
	switch {
	case c.ordered:
		return f.Column(orderColumn)
	case c.isLogs:
		return newestFirstOrder(f)
	}
	return "ALL"
}

func newestFirstOrder(f fields) string {
	return f.BuiltIn("time") + " DESC, " + chsql.UUIDOrder(f.BuiltIn("id")) + " DESC"
}

func (q *Query) writeTail(c *chain, on func(rel string) fields) {
	order := chsql.Identifier(orderColumn)
	keepOrder := func(list string, f fields) string {
		if c.ordered {
			return list + ", " + f.Column(orderColumn) + " AS " + order
		}
		return list
	}
	has := map[string]bool{"id": true}
	for _, name := range builtInOrder {
		has[name] = true
	}
	hasOnly := func(columns []namedValue) {
		has = map[string]bool{}
		for _, col := range columns {
			has[col.name] = true
		}
	}
	taken := on(takenRelation)
	for i, s := range q.tail {
		f := on(c.prev)
		switch s := s.(type) {
		case whereStage:
			c.add("SELECT * FROM %s WHERE %s", c.prev, writeCondition(s.predicate, f, false))
		case projectStage:
			c.add("SELECT %s FROM %s", keepOrder(selectList(s.columns, f), f), c.prev)
			hasOnly(s.columns)
			c.isLogs = false
		case extendStage:
			var replaced []string
			for _, col := range s.columns {
				if has[col.name] {
					replaced = append(replaced, chsql.Identifier(col.name))
				}
				has[col.name] = true
			}
			all := "*"
			if len(replaced) > 0 {
				all = "* EXCEPT (" + strings.Join(replaced, ", ") + ")"
			}
			c.add("SELECT %s, %s FROM %s", all, selectList(s.columns, f), c.prev)
		case summarizeStage:
			if rates := q.rateColumns(s, i, f); rates != "" {
				c.add("SELECT *, %s FROM %s", rates, c.prev)
				f = on(c.prev)
			}
			all := append(append([]namedValue{}, s.by...), s.aggregates...)
			group := ""
			if len(s.by) > 0 {
				positions := make([]string, len(s.by))
				for i := range s.by {
					positions[i] = fmt.Sprint(i + 1)
				}
				group = " GROUP BY " + strings.Join(positions, ", ")
			}
			c.add("SELECT %s FROM %s%s", selectList(all, f), c.prev, group)
			hasOnly(all)
			c.ordered, c.isLogs = false, false
		case sortStage:
			c.add("SELECT %s, row_number() OVER (ORDER BY %s) AS %s FROM %s",
				exceptOrder(c.ordered), orderBy(s.keys, f), order, c.prev)
			c.ordered = true
		case takeStage:
			switch {
			case c.ordered:
				c.add("SELECT * FROM %s ORDER BY %s LIMIT %d", c.prev, f.Column(orderColumn), s.n)
			case c.isLogs:
				c.add("SELECT *, row_number() OVER (ORDER BY %s) AS %s FROM (SELECT * FROM %s ORDER BY %s LIMIT %d) AS %s",
					newestFirstOrder(taken), order, c.prev, newestFirstOrder(f), s.n, takenRelation)
				c.ordered = true
			default:
				c.add("SELECT * FROM %s LIMIT %d", c.prev, s.n)
			}
		case topStage:
			keys := []sortKey{s.key}
			c.add("SELECT *, row_number() OVER (ORDER BY %s) AS %s FROM (SELECT %s FROM %s ORDER BY %s LIMIT %d) AS %s",
				orderBy(keys, taken), order, exceptOrder(c.ordered), c.prev, orderBy(keys, f), s.n, takenRelation)
			c.ordered = true
		case countStage:
			c.add("SELECT count() AS %s FROM %s", chsql.Identifier("Count"), c.prev)
			has = map[string]bool{"Count": true}
			c.ordered, c.isLogs = false, false
		case distinctStage:
			c.add("SELECT DISTINCT %s FROM %s", selectList(s.columns, f), c.prev)
			hasOnly(s.columns)
			c.ordered, c.isLogs = false, false
		}
	}
}

func selectList(columns []namedValue, f fields) string {
	list := make([]string, len(columns))
	for i, col := range columns {
		list[i] = writeValue(col.x, f) + " AS " + chsql.Identifier(col.name)
	}
	return strings.Join(list, ", ")
}

func exceptOrder(ordered bool) string {
	if ordered {
		return "* EXCEPT (" + chsql.Identifier(orderColumn) + ")"
	}
	return "*"
}

func orderBy(keys []sortKey, f fields) string {
	var terms []string
	for _, k := range keys {
		direction := " DESC"
		if k.asc {
			direction = " ASC"
		}
		nulls := " NULLS LAST"
		if k.nullsFirst {
			nulls = " NULLS FIRST"
		}
		if k.x.typ() != dynamicType {
			terms = append(terms, writeValue(k.x, f)+direction+nulls)
			continue
		}
		part := partsOf(k.x, f)
		for _, t := range []storage.AttributeType{storage.NumberAttribute, storage.StringAttribute, storage.BoolAttribute, storage.JSONAttribute} {
			terms = append(terms, part(t)+direction+nulls)
		}
	}
	return strings.Join(terms, ", ")
}

type Column struct {
	Name       string  `json:"name"`
	Type       string  `json:"type"`
	Agg        string  `json:"agg,omitempty"`
	BinSeconds float64 `json:"bin_seconds,omitempty"`
}

func (q *Query) Columns() []Column {
	columns := make([]Column, len(q.output))
	for i, col := range q.output {
		h := q.shape.hints[col.name]
		columns[i] = Column{Name: col.name, Type: col.x.typ().String(), Agg: h.agg, BinSeconds: h.bin.Seconds()}
	}
	return columns
}

func (q *Query) Row(raw []any) []any {
	row := make([]any, len(raw))
	for i, v := range raw {
		row[i] = tableCell(v)
	}
	return row
}

func tableCell(v any) any {
	switch v := v.(type) {
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		return v
	case float32:
		return tableCell(float64(v))
	case []any:
		for i, t := range dynamicParts {
			if i >= len(v) || v[i] == nil {
				continue
			}
			if t != storage.JSONAttribute {
				return tableCell(v[i])
			}
			if j, ok := v[i].(string); ok && json.Valid([]byte(j)) {
				return json.RawMessage(j)
			}
		}
		return nil
	}
	return v
}
