// Package axi writes the output of the CLI for agents, as the AXI rules
// (https://axi.md/) ask: fields, tables and next steps in TOON
// (https://github.com/toon-format/spec), with each key sent one time only.
package axi

import (
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Field writes "key: value".
func Field(w io.Writer, key, value string) {
	fmt.Fprintf(w, "%s: %s\n", key, quote(value))
}

// Table writes the header "name[N]{a,b}:" and one indented line for each
// row, or "name[0]:" with no rows.
func Table(w io.Writer, name string, fields []string, rows [][]string) {
	if len(rows) == 0 {
		fmt.Fprintf(w, "%s[0]:\n", name)
		return
	}
	fmt.Fprintf(w, "%s[%d]{%s}:\n", name, len(rows), strings.Join(fields, ","))
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = quote(cell)
		}
		fmt.Fprintf(w, "  %s\n", strings.Join(cells, ","))
	}
}

// Lines writes "name[N]:" and each line, indented, as it is.
func Lines(w io.Writer, name string, lines ...string) {
	fmt.Fprintf(w, "%s[%d]:\n", name, len(lines))
	for _, line := range lines {
		fmt.Fprintf(w, "  %s\n", line)
	}
}

// Help writes the next steps as the lines "help". It writes nothing for
// no lines.
func Help(w io.Writer, lines ...string) {
	if len(lines) > 0 {
		Lines(w, "help", lines...)
	}
}

// numberLike is a value that a TOON reader reads as a number.
var numberLike = regexp.MustCompile(`(?i)^[+-]?\d+(\.\d+)?(e[+-]?\d+)?$|^0\d+$`)

// quote is s as a TOON value: in quotes when a reader would not read it
// back as the same string (TOON spec §7.2).
func quote(s string) string {
	needs := s == "" || s != strings.Trim(s, " \t") || s == "true" || s == "false" || s == "null" ||
		numberLike.MatchString(s) || strings.ContainsAny(s, `:"\[]{},`) || strings.HasPrefix(s, "-") ||
		strings.HasPrefix(s, "#") || strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 })
	if !needs {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
