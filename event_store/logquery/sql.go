package logquery

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/solidtrace/event_store/logquery/parser"
	"github.com/solidtrace/event_store/pkg/chsql"
	"github.com/solidtrace/event_store/storage"
)

type fields interface {
	Column(name string) string
	BuiltIn(name string) string
	Attribute(t storage.AttributeType, key string) string
}

type Columns interface {
	fields
	SearchText() string
}

type stringColumns interface {
	StringColumn(key string) (string, bool)
}

func (q *Query) Where(cols Columns) string {
	var conditions []string
	for _, s := range q.head {
		switch s := s.(type) {
		case whereStage:
			conditions = append(conditions, writeCondition(s.predicate, cols, false))
		case searchStage:
			conditions = append(conditions, writeSearch(s.terms, cols))
		}
	}
	if len(conditions) == 0 {
		return ""
	}
	return "(" + strings.Join(conditions, ") AND (") + ")"
}

// Left to itself, ClickHouse 26.8 may read all of message before the other
// tests.
func (q *Query) Filter(cols Columns) storage.Filter {
	var rest, message []string
	for _, s := range q.head {
		switch s := s.(type) {
		case whereStage:
			for _, test := range conjuncts(s.predicate) {
				if readsMessage(test) {
					message = append(message, writeCondition(test, cols, false))
				} else {
					rest = append(rest, writeCondition(test, cols, false))
				}
			}
		case searchStage:
			message = append(message, writeSearch(s.terms, cols))
		}
	}
	all := func(conditions []string) string {
		if len(conditions) == 0 {
			return ""
		}
		return "(" + strings.Join(conditions, ") AND (") + ")"
	}
	return storage.Filter{Rest: all(rest), Message: all(message)}
}

func conjuncts(p expr) []expr {
	if p, ok := p.(and); ok {
		return append(conjuncts(p.x), conjuncts(p.y)...)
	}
	return []expr{p}
}

func isMessage(x expr) bool {
	switch x := x.(type) {
	case fieldRef:
		return x.builtIn && x.name == "message"
	case columnRef:
		return x.message
	}
	return false
}

func readsMessage(x expr) bool {
	switch x := x.(type) {
	case fieldRef, columnRef:
		return isMessage(x)
	case partOf:
		return readsMessage(x.x)
	case compare:
		return readsMessage(x.x) || readsMessage(x.y)
	case textMatch:
		return readsMessage(x.x)
	case isEmpty:
		return readsMessage(x.x)
	case and:
		return readsMessage(x.x) || readsMessage(x.y)
	case or:
		return readsMessage(x.x) || readsMessage(x.y)
	case not:
		return readsMessage(x.x)
	case arith:
		return readsMessage(x.x) || readsMessage(x.y)
	case negative:
		return readsMessage(x.x)
	case call:
		for _, arg := range x.args {
			if readsMessage(arg) {
				return true
			}
		}
	case parsedJSON:
		return readsMessage(x.x)
	case member:
		return readsMessage(x.x)
	case jsonValueText:
		return readsMessage(x.x)
	}
	return false
}

func writeCondition(p expr, f fields, negate bool) string {
	switch p := p.(type) {
	case and:
		op := " AND "
		if negate {
			op = " OR "
		}
		return "(" + writeCondition(p.x, f, negate) + op + writeCondition(p.y, f, negate) + ")"
	case or:
		op := " OR "
		if negate {
			op = " AND "
		}
		return "(" + writeCondition(p.x, f, negate) + op + writeCondition(p.y, f, negate) + ")"
	case not:
		return writeCondition(p.x, f, !negate)
	case compare:
		return writeCompare(p, f, negate)
	case isEmpty:
		test := writeIsEmpty(p.x, f)
		if negate {
			return "NOT " + test
		}
		return test
	}
	if p.typ() != boolType {
		panic(fmt.Sprintf("logquery: %T isn't a condition", p))
	}
	var test string
	if m, ok := p.(textMatch); ok {
		test = writeTextMatch(m, f)
	} else {
		test = writeValue(p, f)
	}
	if negate {
		return "NOT coalesce(" + test + ", false)"
	}
	return test
}

func writeCompare(p compare, f fields, negate bool) string {
	equal := p.op == opEq || p.op == opNE
	if equal && p.x.typ() != p.y.typ() {
		return strconv.FormatBool((p.op == opNE) != negate)
	}
	if column, value, ok := stringColumnCompare(p, f); equal && ok {
		if (p.op == opEq) != negate {
			return column + " = " + value
		}
		return column + " != " + value
	}
	x, y := writeValue(p.x, f), writeValue(p.y, f)
	if equal {
		if (p.op == opEq) != negate {
			return x + " = " + y
		}
		return x + " IS DISTINCT FROM " + y
	}
	test := x + " " + string(p.op) + " " + y
	if negate {
		return "NOT coalesce(" + test + ", false)"
	}
	return test
}

func stringColumnCompare(p compare, f fields) (column, value string, ok bool) {
	columns, ok := f.(stringColumns)
	if !ok {
		return "", "", false
	}
	field, other := p.x, p.y
	if _, isLiteral := field.(literal); isLiteral {
		field, other = other, field
	}
	ref, isRef := field.(fieldRef)
	lit, isLiteral := other.(literal)
	if !isRef || ref.builtIn || ref.t != stringType || !isLiteral || lit.Kind != parser.StringLiteral || lit.String == "" {
		return "", "", false
	}
	column, ok = columns.StringColumn(ref.name)
	return column, chsql.String(lit.String), ok
}

func writeIsEmpty(x expr, f fields) string {
	switch x.typ() {
	case stringType:
		v := writeValue(x, f)
		return "(" + v + " IS NULL OR " + v + " = '')"
	case dynamicType:
		part := partsOf(x, f)
		s := part(storage.StringAttribute)
		tests := []string{"(" + s + " IS NULL OR " + s + " = '')"}
		for _, t := range dynamicParts[1:] {
			tests = append(tests, part(t)+" IS NULL")
		}
		return "(" + strings.Join(tests, " AND ") + ")"
	}
	return "(" + writeValue(x, f) + " IS NULL)"
}

func writeValue(x expr, f fields) string {
	switch x := x.(type) {
	case fieldRef:
		if x.builtIn {
			return f.BuiltIn(x.name)
		}
		if t, ok := x.t.attributeType(); ok {
			return f.Attribute(t, x.name)
		}
		parts := make([]string, len(dynamicParts))
		for i, t := range dynamicParts {
			parts[i] = f.Attribute(t, x.name)
		}
		return dynamicValue(parts)
	case columnRef:
		return f.Column(x.name)
	case attributeText:
		return "coalesce(" + f.Attribute(storage.StringAttribute, x.name) + ", " + f.Attribute(storage.JSONAttribute, x.name) + ")"
	case partOf:
		t, _ := x.t.attributeType()
		return partsOf(x.x, f)(t)
	case parsedJSON, member:
		return dynamicOf(partsOf(x, f))
	case jsonValueText:
		part := partsOf(x.x, f)
		return "coalesce(" + part(storage.StringAttribute) + ", " + part(storage.JSONAttribute) + ")"
	case literal:
		return writeLiteral(x.Literal)
	case compare, isEmpty, and, or, not, textMatch:
		return "toBool(coalesce(" + writeCondition(x, f, false) + ", false))"
	case arith:
		return "(" + writeValue(x.x, f) + " " + x.op + " " + writeValue(x.y, f) + ")"
	case negative:
		return "(-" + writeValue(x.x, f) + ")"
	case call:
		return writeCall(x, f)
	case aggregate:
		return writeAggregate(x, f)
	}
	panic(fmt.Sprintf("logquery: unknown expression %T", x))
}

func dynamicValue(parts []string) string {
	return "tuple(" + strings.Join(parts, ", ") + ")"
}

func dynamicOf(part func(storage.AttributeType) string) string {
	parts := make([]string, len(dynamicParts))
	for i, t := range dynamicParts {
		parts[i] = part(t)
	}
	return dynamicValue(parts)
}

func dynamicPart(v string, t storage.AttributeType) string {
	for i, part := range dynamicParts {
		if part == t {
			return fmt.Sprintf("tupleElement(%s, %d)", v, i+1)
		}
	}
	panic("logquery: no dynamic part of type " + string(t))
}

func dynamicMissing(v string) string {
	tests := make([]string, len(dynamicParts))
	for i, t := range dynamicParts {
		tests[i] = dynamicPart(v, t) + " IS NULL"
	}
	return "(" + strings.Join(tests, " AND ") + ")"
}

func writeTextMatch(m textMatch, f fields) string {
	x, term := writeValue(m.x, f), chsql.String(m.pattern)
	switch {
	case m.op == matchRegex:
		return "match(" + x + ", " + term + ")"
	case m.op == matchContains && m.caseSensitive:
		return "position(" + x + ", " + term + ") > 0"
	case m.op == matchContains:
		return caseInsensitivePosition(x, m.pattern) + " > 0"
	}
	if !m.caseSensitive {
		x, term = "lowerUTF8("+x+")", "lowerUTF8("+term+")"
	}
	switch m.op {
	case matchStartsWith:
		return "startsWith(" + x + ", " + term + ")"
	case matchEquals:
		return x + " = " + term
	}
	panic(fmt.Sprintf("logquery: unknown text match %d", m.op))
}

func caseInsensitivePosition(x, pattern string) string {
	for _, r := range pattern {
		if r >= utf8.RuneSelf {
			return "positionCaseInsensitiveUTF8(" + x + ", " + chsql.String(pattern) + ")"
		}
	}
	return "positionCaseInsensitive(" + x + ", " + chsql.String(pattern) + ")"
}

func writeCall(c call, f fields) string {
	arg := func(i int) string { return writeValue(c.args[i], f) }
	switch c.fn {
	case "tostring":
		return writeToString(c.args[0], f)
	case "tolower":
		return "lowerUTF8(" + arg(0) + ")"
	case "toupper":
		return "upperUTF8(" + arg(0) + ")"
	case "strlen":
		return "toFloat64(lengthUTF8(" + arg(0) + "))"
	case "todouble", "toreal":
		return writeToNumber(c.args[0], f)
	case "toint", "tolong":
		return "trunc(" + writeToNumber(c.args[0], f) + ")"
	case "bin", "floor":
		if c.args[0].typ() == timeType {
			return "toStartOfInterval(" + arg(0) + ", " + arg(1) + ")"
		}
		return "(floor(" + arg(0) + " / " + arg(1) + ") * " + arg(1) + ")"
	case "extract":
		return writeExtract(c, f)
	case "substring":
		return writeSubstring(c, f)
	case "round":
		return writeRound(c, f)
	case "array_length":
		j := jsonText(c.args[0], f)
		return "if(JSONType(" + j + ") = 'Array', toFloat64(JSONLength(" + j + ")), NULL)"
	}
	panic("logquery: unknown function " + c.fn)
}

func writeToString(x expr, f fields) string {
	switch x.typ() {
	case stringType:
		return writeValue(x, f)
	case numberType:
		return numberText(writeValue(x, f))
	case boolType:
		return "if(" + writeValue(x, f) + ", 'true', 'false')"
	case timeType:
		return "formatDateTime(" + writeValue(x, f) + ", '%Y-%m-%dT%H:%i:%S.%fZ')"
	case dynamicType:
		part := partsOf(x, f)
		return fmt.Sprintf("coalesce(%s, %s, toString(%s), %s)", part(storage.StringAttribute),
			numberText(part(storage.NumberAttribute)), part(storage.BoolAttribute), part(storage.JSONAttribute))
	}
	return "toString(" + writeValue(x, f) + ")"
}

func partsOf(x expr, f fields) func(storage.AttributeType) string {
	switch x := x.(type) {
	case fieldRef:
		return func(t storage.AttributeType) string { return f.Attribute(t, x.name) }
	case parsedJSON:
		return parsedParts(writeValue(x.x, f))
	case member:
		v := writeMember(x, f)
		return jsonParts(v, v)
	}
	v := writeValue(x, f)
	return func(t storage.AttributeType) string { return dynamicPart(v, t) }
}

func jsonParts(v, raw string) func(storage.AttributeType) string {
	is := "JSONType(" + v + ")"
	return func(t storage.AttributeType) string {
		switch t {
		case storage.StringAttribute:
			return "if(" + is + " = 'String', JSONExtractString(" + v + "), NULL)"
		case storage.NumberAttribute:
			return "if(" + is + " IN ('Int64', 'UInt64', 'Double'), JSONExtractFloat(" + v + "), NULL)"
		case storage.BoolAttribute:
			return "if(" + is + " = 'Bool', toBool(JSONExtractBool(" + v + ")), NULL)"
		}
		return "if(" + is + " IN ('Array', 'Object'), " + raw + ", NULL)"
	}
}

func parsedParts(s string) func(storage.AttributeType) string {
	parts := jsonParts(s, "JSONExtractRaw("+s+")")
	return func(t storage.AttributeType) string {
		if t == storage.StringAttribute {
			return "if(isValidJSON(" + s + "), " + parts(t) + ", " + s + ")"
		}
		return parts(t)
	}
}

func jsonText(x expr, f fields) string {
	switch x := x.(type) {
	case parsedJSON:
		return writeValue(x.x, f)
	case member:
		return writeMember(x, f)
	}
	return partsOf(x, f)(storage.JSONAttribute)
}

func writeMember(m member, f fields) string {
	args := []string{jsonText(m.x, f)}
	var arrays []string
	for _, step := range m.path {
		if !step.element {
			args = append(args, chsql.String(step.key))
			continue
		}
		arrays = append(arrays, "JSONType("+strings.Join(args, ", ")+") = 'Array'")
		index := step.index
		if index >= 0 {
			index++
		}
		args = append(args, strconv.Itoa(index))
	}
	raw := "JSONExtractRaw(" + strings.Join(args, ", ") + ")"
	if len(arrays) == 0 {
		return raw
	}
	return "if(" + strings.Join(arrays, " AND ") + ", " + raw + ", '')"
}

func numberText(n string) string {
	return fmt.Sprintf("if(%[1]s = trunc(%[1]s) AND abs(%[1]s) < 1e15, toString(toInt64(%[1]s)), toString(%[1]s))", n)
}

func writeToNumber(x expr, f fields) string {
	switch x.typ() {
	case numberType:
		return writeValue(x, f)
	case stringType:
		return "toFloat64OrNull(" + writeValue(x, f) + ")"
	case boolType:
		return "toFloat64(" + writeValue(x, f) + ")"
	case dynamicType:
		part := partsOf(x, f)
		return fmt.Sprintf("coalesce(%s, toFloat64OrNull(%s), toFloat64(%s))",
			part(storage.NumberAttribute), part(storage.StringAttribute), part(storage.BoolAttribute))
	}
	return "toFloat64OrNull(toString(" + writeValue(x, f) + "))"
}

func writeExtract(c call, f fields) string {
	regex, group := c.args[0].(literal).String, c.args[1].(literal).Number
	if group > float64(regexp.MustCompile(regex).NumSubexp()) {
		return "CAST(NULL AS Nullable(String))"
	}
	return fmt.Sprintf("nullIf(regexpExtract(%s, %s, %d), '')", writeValue(c.args[2], f), chsql.String(regex), int(group))
}

func writeSubstring(c call, f fields) string {
	s := writeValue(c.args[0], f)
	var from string
	if l, ok := c.args[1].(literal); ok && l.Number >= 0 && l.Number < 1<<53 {
		from = strconv.FormatInt(int64(l.Number)+1, 10)
	} else {
		start := "toInt64(" + writeValue(c.args[1], f) + ")"
		from = fmt.Sprintf("if(%[2]s < 0, greatest(toInt64(lengthUTF8(%[1]s)) + %[2]s, 0), %[2]s) + 1", s, start)
	}
	if len(c.args) == 2 {
		return "substringUTF8(" + s + ", " + from + ")"
	}
	return "substringUTF8(" + s + ", " + from + ", greatest(toInt64(" + writeValue(c.args[2], f) + "), 0))"
}

// KQL rounds halves away from zero, where ClickHouse's round takes a
// Float64's halves to even.
func writeRound(c call, f fields) string {
	x, digits := writeValue(c.args[0], f), "0"
	if len(c.args) == 2 {
		digits = "trunc(" + writeValue(c.args[1], f) + ")"
	}
	scale := "pow(10, least(abs(" + digits + "), 308))"
	scaled := fmt.Sprintf("if(%[1]s < 0, %[2]s / %[3]s, %[2]s * %[3]s)", digits, x, scale)
	rounded := fmt.Sprintf("(trunc(%[1]s) + sign(%[1]s) * (abs(%[1]s - trunc(%[1]s)) >= 0.5))", scaled)
	return fmt.Sprintf("if(abs(%[1]s) >= 4503599627370496, %[2]s, if(%[3]s < 0, %[4]s * %[5]s, %[4]s / %[5]s))",
		scaled, x, digits, rounded, scale)
}

func writeAggregate(a aggregate, f fields) string {
	switch a.fn {
	case "count":
		return "count()"
	case "rate":
		return "coalesce(count() / nullIf(minOrNull(" + f.Column(binSecondsColumn) + "), 0), 0)"
	case "peak_rate":
		return "coalesce(maxOrNull(" + f.Column(secondCountColumn) + "), 0)"
	case "countif":
		return "countIf(" + writeValue(a.x, f) + ")"
	case "dcount":
		v := writeValue(a.x, f)
		if a.x.typ() == dynamicType {
			return "uniqIf(" + v + ", NOT " + dynamicMissing(v) + ")"
		}
		return "uniq(" + v + ")"
	case "percentile":
		return "toFloat64(quantileTDigestOrNull(" + strconv.FormatFloat(a.percent/100, 'g', -1, 64) + ")(" + writeValue(a.x, f) + "))"
	}
	return a.fn + "OrNull(" + writeValue(a.x, f) + ")"
}

func writeLiteral(l Literal) string {
	switch l.Kind {
	case parser.NumberLiteral:
		return "toFloat64(" + strconv.FormatFloat(l.Number, 'g', -1, 64) + ")"
	case parser.BoolLiteral:
		return strconv.FormatBool(l.Bool)
	case parser.DateTimeLiteral:
		return chsql.Time(l.Time)
	case parser.TimespanLiteral:
		return "toIntervalMicrosecond(" + strconv.FormatInt(l.Timespan.Microseconds(), 10) + ")"
	default:
		return chsql.String(l.String)
	}
}

func writeSearch(terms []string, cols Columns) string {
	var matches []string
	for _, term := range terms {
		matches = append(matches,
			caseInsensitivePosition(cols.BuiltIn("message"), term)+" > 0",
			caseInsensitivePosition(cols.SearchText(), term)+" > 0")
	}
	return strings.Join(matches, " OR ")
}
