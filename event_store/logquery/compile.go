package logquery

import (
	"fmt"
	"time"

	"github.com/solidtrace/event_store/logquery/parser"
	"github.com/solidtrace/event_store/storage"
)

type Error = parser.Error

type Bounds struct {
	From, To time.Time
	Now      time.Time
}

type Query struct {
	head       []stage
	tail       []stage
	text       string
	spans      []parser.Span
	tree       *parser.Query
	heads      int
	parameters []string

	from, to time.Time
	table    bool
	take     int
	hasTake  bool
	reads    []attrKey
	output   []namedValue
	shape    shape
}

func Compile(source string, bounds Bounds, values map[string][]string) (*Query, error) {
	tree, err := parser.Parse(source)
	if err != nil {
		return nil, err
	}
	q := &Query{from: bounds.From.UTC(), to: bounds.To.UTC(), text: source, tree: tree}
	c := &compiler{text: source, bounds: bounds, values: values, scope: logScope(), reads: map[attrKey]bool{}}
	inHead := true
	for _, s := range tree.Stages {
		if inHead {
			switch s.(type) {
			case *parser.WhereStage, *parser.SearchStage:
			default:
				inHead = false
				c.tail = true
				q.narrow()
				c.bounds.From, c.bounds.To = q.from, q.to
			}
		}
		compiled, err := c.stage(s, q)
		if err != nil {
			return nil, err
		}
		q.spans = append(q.spans, s.Span())
		if inHead {
			q.heads++
		}
		if w, ok := compiled.(whereStage); ok && isAlways(w.predicate) {
			continue
		}
		if inHead {
			q.head = append(q.head, compiled)
		} else {
			q.tail = append(q.tail, compiled)
		}
	}
	if inHead {
		q.narrow()
	}
	q.parameters = c.parameters
	q.finish(c)
	return q, nil
}

func (q *Query) Parameters() []string {
	return q.parameters
}

func (q *Query) Range() (from, to time.Time) {
	return q.from, q.to
}

func (q *Query) Table() bool {
	return q.table
}

func (q *Query) Take() (int, bool) {
	return q.take, q.hasTake
}

func (q *Query) FillGaps() bool {
	return q.shape.fillGaps
}

func errorAt(node parser.Node, format string, args ...any) *Error {
	return &Error{Span: node.Span(), Message: fmt.Sprintf(format, args...)}
}

type compiler struct {
	text       string
	bounds     Bounds
	values     map[string][]string
	parameters []string
	inNot      bool
	scope      scope
	tail       bool
	reads      map[attrKey]bool
	readOrder  []attrKey
	names      []string
}

func (c *compiler) read(t storage.AttributeType, key string) {
	if !c.tail {
		return
	}
	k := attrKey{t: t, key: key}
	if !c.reads[k] {
		c.reads[k] = true
		c.readOrder = append(c.readOrder, k)
	}
}

func (c *compiler) mark() (forget func()) {
	reads, names := len(c.readOrder), len(c.names)
	return func() {
		for _, k := range c.readOrder[reads:] {
			delete(c.reads, k)
		}
		c.readOrder, c.names = c.readOrder[:reads], c.names[:names]
	}
}

func (c *compiler) named(key string) {
	for _, name := range c.names {
		if name == key {
			return
		}
	}
	c.names = append(c.names, key)
}

type scope struct {
	logs    bool
	columns []column
}

type column struct {
	name    string
	t       valueType
	message bool
}

func logScope() scope {
	return scope{logs: true}
}

func (s scope) lookup(name string) (column, bool) {
	for _, col := range s.columns {
		if col.name == name {
			return col, true
		}
	}
	return column{}, false
}

func (s scope) names() []string {
	names := make([]string, len(s.columns))
	for i, col := range s.columns {
		names[i] = col.name
	}
	return names
}

var builtInFields = map[string]valueType{
	"time": timeType, "level": stringType, "message": stringType, "service": stringType,
	"environment": stringType, "trace_id": stringType, "span_id": stringType,
}

var builtInOrder = []string{"time", "level", "message", "service", "environment", "trace_id", "span_id"}

type BuiltInField struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

func BuiltInFields() []BuiltInField {
	fields := make([]BuiltInField, len(builtInOrder))
	for i, name := range builtInOrder {
		fields[i] = BuiltInField{Name: name, Type: builtInFields[name].String()}
	}
	return fields
}

var fieldAliases = map[string]string{"_time": "time"}

type attrKey struct {
	t   storage.AttributeType
	key string
}
