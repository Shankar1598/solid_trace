package dispatcher

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
)

func triggers(text, word string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), word)
	if !ok {
		return false
	}
	next, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || unicode.IsSpace(next)
}

func messageText(text string) string {
	text = strings.TrimSpace(text)
	if len(text) <= dispatcherapi.MaxMessage {
		return text
	}
	cut := dispatcherapi.MaxMessage
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
