package wrapper

import (
	"cmp"
	"slices"
	"strings"
)

type mask struct{ replacer *strings.Replacer }

func newMask(secrets []string) mask {
	secrets = slices.DeleteFunc(slices.Clone(secrets), func(s string) bool { return s == "" })
	if len(secrets) == 0 {
		return mask{}
	}
	// The replacer takes the first value that matches at a place: a value
	// that has another value in it goes first.
	slices.SortFunc(secrets, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	pairs := make([]string, 0, 2*len(secrets))
	for _, s := range secrets {
		pairs = append(pairs, s, strings.Repeat("*", len(s)))
	}
	return mask{strings.NewReplacer(pairs...)}
}

func (m mask) bytes(b []byte) []byte {
	if m.replacer == nil {
		return b
	}
	return []byte(m.replacer.Replace(string(b)))
}
