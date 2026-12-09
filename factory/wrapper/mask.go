package wrapper

import (
	"cmp"
	"slices"
	"strings"
)

// mask keeps the values of the Run secrets (Task.Secrets) out of what the
// wrapper sends out of the machine: each byte of a value becomes '*'. The
// length stays the same, so the offsets of an Agent session's file stay
// valid. It masks a value as it is, and as a JSON string has it (a '"' or
// a '\' with a '\' before it), as the transcript and the wrapper's calls
// have it.
//
// Each JSON line stays valid because '*' needs no escape in a JSON string,
// and the mask changes an escaped value as one unit, so no escape stays
// cut in two. This holds while a value is only in JSON strings. The
// Dispatcher refuses a value of fewer than 8 characters (minRunSecret),
// because a short value, such as 42 or id, is also in JSON keys and
// numbers.
//
// Two places use it: the calls to the Dispatcher (client.send) and the
// upload of the Agent sessions (capture's Mask). It does not apply to the
// agent's commits.
type mask struct{ replacer *strings.Replacer }

var jsonEscape = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

func newMask(secrets []string) mask {
	var forms []string
	for _, s := range secrets {
		if s == "" {
			continue
		}
		forms = append(forms, s)
		if escaped := jsonEscape.Replace(s); escaped != s {
			forms = append(forms, escaped)
		}
	}
	if len(forms) == 0 {
		return mask{}
	}
	// The replacer takes the first form that matches at a place: a value
	// that has another value in it goes first.
	slices.SortFunc(forms, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	pairs := make([]string, 0, 2*len(forms))
	for _, f := range forms {
		pairs = append(pairs, f, strings.Repeat("*", len(f)))
	}
	return mask{strings.NewReplacer(pairs...)}
}

// bytes gives b with each value masked. With no value, it gives b.
func (m mask) bytes(b []byte) []byte {
	if m.replacer == nil {
		return b
	}
	return []byte(m.replacer.Replace(string(b)))
}
