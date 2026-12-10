package redaction

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"sync"
)

type Pattern struct {
	Name, Expr string
	// Go's regexp finds a literal prefix about 100 times faster than one
	// behind \b.
	WordStart bool
}

var Defaults = []Pattern{
	{Name: "Anthropic API keys and Claude OAuth tokens", Expr: `sk-ant-[A-Za-z0-9_-]{20,}`},
	{Name: "Bitbucket access tokens", Expr: `ATCTT3xFfGN0[A-Za-z0-9_=-]{20,}`},
	{Name: "Bitbucket app passwords", Expr: `ATBB[A-Za-z0-9]{28,}\b`, WordStart: true},
	{Name: "Atlassian API tokens", Expr: `ATATT3xFfGF0[A-Za-z0-9_=-]{20,}`},
}

const (
	MaxPatterns      = 100
	MaxPatternLength = 1024
)

func Check(expr string) error {
	switch {
	case strings.TrimSpace(expr) == "":
		return errors.New("The pattern is empty.")
	case len(expr) > MaxPatternLength:
		return fmt.Errorf("The pattern is longer than %d bytes.", MaxPatternLength)
	}
	re, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return fmt.Errorf("This is not a valid pattern (Go regular expression syntax): %v.", err)
	}
	if _, err := regexp.Compile(expr); err != nil {
		return fmt.Errorf("This is not a valid pattern (Go regular expression syntax): %v.", err)
	}
	switch {
	case canMatch(re, '"'):
		return errors.New(`The pattern can match a quote ("), so a replacement could break a JSON line. ` +
			`Use a character class that leaves it out, as [A-Za-z0-9_-] does.`)
	case canMatch(re, '\\'):
		return errors.New(`The pattern can match a backslash (\), so a replacement could break a JSON line. ` +
			`Use a character class that leaves it out, as [A-Za-z0-9_-] does.`)
	}
	return nil
}

func canMatch(re *syntax.Regexp, r rune) bool {
	switch re.Op {
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return true
	case syntax.OpLiteral:
		for _, lit := range re.Rune {
			if lit == r {
				return true
			}
		}
	case syntax.OpCharClass:
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if re.Rune[i] <= r && r <= re.Rune[i+1] {
				return true
			}
		}
	}
	for _, sub := range re.Sub {
		if canMatch(sub, r) {
			return true
		}
	}
	return false
}

type Set struct {
	patterns []compiled
}

type compiled struct {
	re        *regexp.Regexp
	wordStart bool
}

func New(extra []string) (*Set, error) {
	if len(extra) > MaxPatterns {
		return nil, fmt.Errorf("%d extra patterns, more than %d", len(extra), MaxPatterns)
	}
	set := &Set{}
	for _, p := range Defaults {
		set.patterns = append(set.patterns, compiled{regexp.MustCompile(p.Expr), p.WordStart})
	}
	for i, expr := range extra {
		if err := Check(expr); err != nil {
			return nil, fmt.Errorf("extra pattern %d (%q): %w", i+1, expr, err)
		}
		set.patterns = append(set.patterns, compiled{re: regexp.MustCompile(expr)})
	}
	return set, nil
}

func isWordByte(b byte) bool {
	return b == '_' || ('0' <= b && b <= '9') || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

func wordStart(piece []byte, i int) bool {
	if i == 0 || !isWordByte(piece[i-1]) {
		return true
	}
	if strings.IndexByte("nrtbf", piece[i-1]) >= 0 && escapeAt(piece, i-2) {
		return true
	}
	if i >= 6 && piece[i-5] == 'u' && escapeAt(piece, i-6) {
		var r rune
		for _, h := range piece[i-4 : i] {
			switch {
			case '0' <= h && h <= '9':
				r = r<<4 | rune(h-'0')
			case 'a' <= h && h <= 'f':
				r = r<<4 | rune(h-'a'+10)
			case 'A' <= h && h <= 'F':
				r = r<<4 | rune(h-'A'+10)
			default:
				return false
			}
		}
		return r >= 0x80 || !isWordByte(byte(r))
	}
	return false
}

func escapeAt(piece []byte, i int) bool {
	n := 0
	for ; i >= 0 && piece[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

func (s *Set) Unit(unit []byte, jsonl bool) {
	if !jsonl {
		s.piece(unit)
		return
	}
	for len(unit) > 0 {
		end := slices.Index(unit, '\n')
		if end < 0 {
			end = len(unit)
		}
		s.piece(unit[:end])
		unit = unit[min(end+1, len(unit)):]
	}
}

func (s *Set) piece(piece []byte) {
	var spans [][]int
	for _, p := range s.patterns {
		for _, m := range p.re.FindAllIndex(piece, -1) {
			if m[1] > m[0] && (!p.wordStart || wordStart(piece, m[0])) {
				spans = append(spans, m)
			}
		}
	}
	if len(spans) == 0 {
		return
	}
	marked := make([]bool, len(piece))
	for _, m := range spans {
		for i := m[0]; i < m[1]; i++ {
			marked[i] = true
		}
	}
	if !json.Valid(piece) {
		for i, m := range marked {
			if m {
				piece[i] = '*'
			}
		}
		return
	}
	inString := false
	for i := 0; i < len(piece); i++ {
		switch b := piece[i]; {
		case !inString:
			inString = b == '"'
		case b == '"':
			inString = false
		case b == '\\':
			if piece[i+1] == 'u' {
				i += 5
			} else {
				i++
			}
		case marked[i]:
			piece[i] = '*'
		}
	}
}

type Source func() ([]string, error)

type Follower struct {
	source Source

	mu   sync.Mutex
	key  string
	set  *Set
	read bool
}

func NewFollower(source Source) *Follower {
	return &Follower{source: source}
}

func (f *Follower) Current() (*Set, error) {
	extra, err := f.source()
	if err != nil {
		return nil, err
	}
	key := strings.Join(extra, "\x00")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.read && key == f.key {
		return f.set, nil
	}
	set, err := New(extra)
	if err != nil {
		return nil, err
	}
	f.key, f.set, f.read = key, set, true
	return set, nil
}
