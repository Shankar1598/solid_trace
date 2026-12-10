package logquery

import (
	"fmt"
	"strings"

	"github.com/solidtrace/event_store/pkg/chsql"
	"github.com/solidtrace/event_store/storage"
)

const readableLogs = "logs"

func (q *Query) ReadableSQL() string {
	on := func(rel string) fields { return storage.ClickHouseColumns{Table: rel} }
	where := q.Where(storage.ClickHouseColumns{})
	if !q.table {
		final := "SELECT * FROM " + readableLogs
		if where != "" {
			final += "\nWHERE " + where
		}
		final += "\nORDER BY " + newestFirstOrder(storage.ClickHouseColumns{})
		if q.hasTake {
			final += fmt.Sprintf(" LIMIT %d", q.take)
		}
		return final
	}

	c := &chain{prev: readableLogs, isLogs: true}
	if where != "" {
		c.add("SELECT * FROM %s WHERE %s", c.prev, where)
	}
	q.writeTail(c, on)
	last := on(c.prev)
	list := make([]string, len(q.output))
	keys := make([]string, len(q.output))
	for i, col := range q.output {
		value := writeValue(col.x, last)
		keys[i] = value
		if col.x.typ() == dynamicType {
			value = dynamicSQLValue(col.x, last)
		}
		list[i] = value + " AS " + chsql.Identifier(col.name)
	}
	order := c.order(last)
	if order == "ALL" {
		order = strings.Join(keys, ", ")
	}
	ctes := make([]string, len(c.ctes))
	for i, cte := range c.ctes {
		ctes[i] = cte.name + " AS (\n  " + cte.sql + "\n)"
	}
	return "WITH\n" + strings.Join(ctes, ",\n") + fmt.Sprintf("\nSELECT %s\nFROM %s\nORDER BY %s",
		strings.Join(list, ", "), c.prev, order)
}

func dynamicSQLValue(x expr, f fields) string {
	part := partsOf(x, f)
	var cases []string
	for _, t := range dynamicParts[:len(dynamicParts)-1] {
		cases = append(cases, "isNotNull("+part(t)+"), "+part(t)+"::Dynamic")
	}
	return "multiIf(" + strings.Join(cases, ", ") + ", " + part(storage.JSONAttribute) + "::Dynamic)"
}
