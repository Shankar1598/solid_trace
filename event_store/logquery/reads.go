package logquery

import (
	"slices"
	"strings"

	"github.com/solidtrace/event_store/logquery/parser"
)

type ReadScope struct {
	Services, Files []string
}

func (s ReadScope) Keeps(service, file string) bool {
	return (s.Services == nil || slices.Contains(s.Services, service)) &&
		(s.Files == nil || slices.Contains(s.Files, file))
}

func (s ReadScope) OnFile(file string) ReadScope {
	s.Files = intersect(s.Files, []string{file})
	return s
}

func (q *Query) Scope() ReadScope {
	var scope ReadScope
	for _, s := range q.head {
		w, ok := s.(whereStage)
		if !ok {
			continue
		}
		for _, condition := range conjuncts(w.predicate) {
			if values, ok := equalsAny(condition, "service", true); ok {
				scope.Services = intersect(scope.Services, values)
			} else if values, ok := equalsAny(condition, "file", false); ok {
				scope.Files = intersect(scope.Files, values)
			}
		}
	}
	return scope
}

func equalsAny(p expr, name string, builtIn bool) (values []string, ok bool) {
	switch p := p.(type) {
	case or:
		x, ok := equalsAny(p.x, name, builtIn)
		if !ok {
			return nil, false
		}
		y, ok := equalsAny(p.y, name, builtIn)
		return append(x, y...), ok
	case compare:
		field, value := p.x, p.y
		if _, ok := field.(literal); ok {
			field, value = value, field
		}
		ref, isRef := field.(fieldRef)
		lit, isLit := value.(literal)
		if p.op != opEq || !isRef || ref.name != name || ref.builtIn != builtIn || !isLit || lit.Kind != parser.StringLiteral {
			return nil, false
		}
		return []string{lit.String}, true
	}
	return nil, false
}

func intersect(a, b []string) []string {
	if a == nil {
		return slices.Clone(b)
	}
	if b == nil {
		return a
	}
	both := []string{}
	for _, v := range a {
		if slices.Contains(b, v) && !slices.Contains(both, v) {
			both = append(both, v)
		}
	}
	return both
}

func (q *Query) MatchesText() bool {
	for _, s := range slices.Concat(q.head, q.tail) {
		var exprs []expr
		switch s := s.(type) {
		case searchStage:
			return true
		case whereStage:
			exprs = []expr{s.predicate}
		case projectStage:
			exprs = valuesOf(s.columns)
		case extendStage:
			exprs = valuesOf(s.columns)
		case summarizeStage:
			exprs = valuesOf(slices.Concat(s.by, s.aggregates))
		case distinctStage:
			exprs = valuesOf(s.columns)
		case sortStage:
			for _, k := range s.keys {
				exprs = append(exprs, k.x)
			}
		case topStage:
			exprs = []expr{s.key.x}
		}
		for _, x := range exprs {
			if anyOf(x, readsMessageText) {
				return true
			}
		}
	}
	return false
}

func valuesOf(columns []namedValue) []expr {
	exprs := make([]expr, len(columns))
	for i, col := range columns {
		exprs[i] = col.x
	}
	return exprs
}

func readsMessageText(x expr) bool {
	switch x := x.(type) {
	case textMatch:
		return readsMessage(x.x)
	case call:
		return slices.ContainsFunc(x.args, readsMessage)
	case parsedJSON:
		return readsMessage(x.x)
	}
	return false
}

func anyOf(x expr, f func(expr) bool) bool {
	if x == nil {
		return false
	}
	if f(x) {
		return true
	}
	switch x := x.(type) {
	case compare:
		return anyOf(x.x, f) || anyOf(x.y, f)
	case textMatch:
		return anyOf(x.x, f)
	case isEmpty:
		return anyOf(x.x, f)
	case and:
		return anyOf(x.x, f) || anyOf(x.y, f)
	case or:
		return anyOf(x.x, f) || anyOf(x.y, f)
	case not:
		return anyOf(x.x, f)
	case arith:
		return anyOf(x.x, f) || anyOf(x.y, f)
	case negative:
		return anyOf(x.x, f)
	case partOf:
		return anyOf(x.x, f)
	case call:
		return slices.ContainsFunc(x.args, func(arg expr) bool { return anyOf(arg, f) })
	case aggregate:
		return anyOf(x.x, f)
	case parsedJSON:
		return anyOf(x.x, f)
	case member:
		return anyOf(x.x, f)
	case jsonValueText:
		return anyOf(x.x, f)
	}
	return false
}

func OnFile(text, file string) string {
	filter := "where file == " + quote(file)
	tree, err := parser.Parse(text)
	if err == nil && tree.Source != nil {
		end := tree.Source.NameSpan.End
		return text[:end] + " | " + filter + text[end:]
	}
	rest := strings.TrimSpace(text)
	switch {
	case rest == "":
		return filter
	case strings.HasPrefix(rest, "|"):
		return filter + " " + rest
	}
	return filter + " | " + rest
}

func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
