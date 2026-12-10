package wrapper

import (
	"cmp"
	"slices"
	"strings"
)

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

func (m mask) bytes(b []byte) []byte {
	if m.replacer == nil {
		return b
	}
	return []byte(m.replacer.Replace(string(b)))
}
