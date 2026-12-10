package logquery

import (
	"fmt"

	"github.com/solidtrace/event_store/logquery/parser"
)

func SourceOf(text string) string {
	tree, err := parser.Parse(text)
	if err != nil || tree.Source == nil {
		return ""
	}
	return tree.Source.Name
}

func CheckSource(text, slug string) error {
	tree, err := parser.Parse(text)
	if err != nil || tree.Source == nil || slug == "" {
		return nil
	}
	if name := tree.Source.Name; name != "logs" && name != slug {
		return &Error{Span: tree.Source.NameSpan, Message: fmt.Sprintf("expected ['%s'], this Project's slug, or logs, got %q", slug, name)}
	}
	return nil
}
