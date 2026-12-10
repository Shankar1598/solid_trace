package parser

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type TokenKind int

const (
	TokenIdentifier TokenKind = 1 + iota
	TokenQuotedIdentifier
	TokenNumber
	TokenString
	TokenTimespan
	TokenDateTime
	TokenParam

	TokenAnd
	TokenOr

	TokenPipe
	TokenDot
	TokenComma
	TokenLParen
	TokenRParen
	TokenLBracket
	TokenRBracket
	TokenPlus
	TokenMinus
	TokenStar
	TokenSlash
	TokenMod
	TokenAssign
	TokenEq
	TokenNE
	TokenLT
	TokenLE
	TokenGT
	TokenGE
	TokenEqCI
	TokenNECI
	TokenBang

	TokenContains
	TokenNotContains
	TokenContainsCS
	TokenNotContainsCS
	TokenStartsWith
	TokenNotStartsWith
	TokenStartsWithCS
	TokenNotStartsWithCS
	TokenMatchesRegex
	TokenIn
	TokenNotIn

	TokenError TokenKind = -1
)

type Token struct {
	Kind  TokenKind
	Span  Span
	Value string
}

var symbols = []struct {
	text string
	kind TokenKind
}{
	{"==", TokenEq}, {"!=", TokenNE}, {"=~", TokenEqCI}, {"!~", TokenNECI}, {"<=", TokenLE}, {">=", TokenGE},
	{"!", TokenBang},
	{"|", TokenPipe}, {".", TokenDot}, {",", TokenComma}, {"(", TokenLParen}, {")", TokenRParen},
	{"]", TokenRBracket}, {"+", TokenPlus}, {"-", TokenMinus}, {"*", TokenStar},
	{"/", TokenSlash}, {"%", TokenMod}, {"=", TokenAssign}, {"<", TokenLT}, {">", TokenGT},
}

func Scan(source string) []Token {
	s := &scanner{source: source}
	var tokens []Token
	for {
		s.skipSpaceAndComments()
		if s.pos >= len(source) {
			return tokens
		}
		tokens = append(tokens, s.token())
	}
}

type scanner struct {
	source string
	pos    int
}

func (s *scanner) peek() rune {
	r, _ := utf8.DecodeRuneInString(s.source[s.pos:])
	return r
}

func (s *scanner) skipSpaceAndComments() {
	for s.pos < len(s.source) {
		rest := s.source[s.pos:]
		r, size := utf8.DecodeRuneInString(rest)
		switch {
		case unicode.IsSpace(r):
			s.pos += size
		case strings.HasPrefix(rest, "//"):
			if end := strings.IndexByte(rest, '\n'); end >= 0 {
				s.pos += end + 1
			} else {
				s.pos = len(s.source)
			}
		default:
			return
		}
	}
}

func (s *scanner) token() Token {
	start := s.pos
	rest := s.source[start:]
	r := s.peek()
	switch {
	case r == '$':
		return s.param()
	case isIdentStart(r):
		return s.identifier()
	case isDigit(r):
		return s.number()
	case r == '"' || r == '\'':
		return s.string()
	case strings.HasPrefix(rest, "['") || strings.HasPrefix(rest, `["`):
		return s.quotedIdentifier()
	case r == '[':
		s.pos++
		return Token{Kind: TokenLBracket, Span: newSpan(start, s.pos)}
	}
	for _, sym := range symbols {
		if strings.HasPrefix(rest, sym.text) {
			s.pos += len(sym.text)
			return Token{Kind: sym.kind, Span: newSpan(start, s.pos)}
		}
	}
	_, size := utf8.DecodeRuneInString(rest)
	s.pos += size
	return errorToken(newSpan(start, s.pos), "unexpected %q", rest[:size])
}

func errorToken(span Span, format string, args ...any) Token {
	return Token{Kind: TokenError, Span: span, Value: fmt.Sprintf(format, args...)}
}

func (s *scanner) identifier() Token {
	start := s.pos
	for s.pos < len(s.source) && isIdentPart(s.peek()) {
		s.pos += utf8.RuneLen(s.peek())
	}
	value := s.source[start:s.pos]
	if value == "datetime" {
		if tok, ok := s.dateTime(start); ok {
			return tok
		}
	}
	kind := TokenIdentifier
	switch value {
	case "and":
		kind = TokenAnd
	case "or":
		kind = TokenOr
	}
	return Token{Kind: kind, Span: newSpan(start, s.pos), Value: value}
}

func (s *scanner) param() Token {
	start := s.pos
	s.pos++
	if s.pos >= len(s.source) || !isIdentStart(s.peek()) {
		return errorToken(newSpan(start, s.pos), "expected a filter's name after $, such as $service")
	}
	for s.pos < len(s.source) && isIdentPart(s.peek()) {
		s.pos += utf8.RuneLen(s.peek())
	}
	return Token{Kind: TokenParam, Span: newSpan(start, s.pos), Value: s.source[start+1 : s.pos]}
}

func (s *scanner) dateTime(start int) (Token, bool) {
	open := s.pos
	for open < len(s.source) && (s.source[open] == ' ' || s.source[open] == '\t') {
		open++
	}
	if open >= len(s.source) || s.source[open] != '(' {
		return Token{}, false
	}
	end := strings.IndexByte(s.source[open:], ')')
	if end < 0 {
		s.pos = len(s.source)
		return errorToken(newSpan(start, s.pos), "expected ) after datetime(…"), true
	}
	s.pos = open + end + 1
	text := strings.TrimSpace(s.source[open+1 : open+end])
	if len(text) >= 2 && (text[0] == '"' || text[0] == '\'') && text[len(text)-1] == text[0] {
		text = text[1 : len(text)-1]
	}
	return Token{Kind: TokenDateTime, Span: newSpan(start, s.pos), Value: text}, true
}

var timespanUnits = map[string]time.Duration{
	"d": 24 * time.Hour, "day": 24 * time.Hour, "days": 24 * time.Hour,
	"h": time.Hour, "hr": time.Hour, "hrs": time.Hour, "hour": time.Hour, "hours": time.Hour,
	"m": time.Minute, "min": time.Minute, "minute": time.Minute, "minutes": time.Minute,
	"s": time.Second, "sec": time.Second, "second": time.Second, "seconds": time.Second,
	"ms": time.Millisecond, "milli": time.Millisecond, "millis": time.Millisecond,
	"millisecond": time.Millisecond, "milliseconds": time.Millisecond,
	"microsecond": time.Microsecond, "microseconds": time.Microsecond,
	"tick": 100 * time.Nanosecond, "ticks": 100 * time.Nanosecond,
}

func ParseTimespan(text string) (time.Duration, error) {
	i := strings.IndexFunc(text, func(r rune) bool { return !isDigit(r) && r != '.' })
	if i <= 0 {
		return 0, fmt.Errorf("%q isn't a timespan", text)
	}
	unit, ok := timespanUnits[text[i:]]
	if !ok {
		return 0, fmt.Errorf("%q isn't a timespan; use a unit such as d, h, m, s or ms", text)
	}
	n, err := strconv.ParseFloat(text[:i], 64)
	if err != nil {
		return 0, fmt.Errorf("%q isn't a timespan", text)
	}
	return time.Duration(n * float64(unit)), nil
}

func (s *scanner) number() Token {
	start := s.pos
	s.digits()
	if s.pos+1 < len(s.source) && s.source[s.pos] == '.' && isDigit(rune(s.source[s.pos+1])) {
		s.pos++
		s.digits()
	}
	if s.pos < len(s.source) && (s.source[s.pos] == 'e' || s.source[s.pos] == 'E') {
		save := s.pos
		s.pos++
		if s.pos < len(s.source) && (s.source[s.pos] == '+' || s.source[s.pos] == '-') {
			s.pos++
		}
		if s.pos < len(s.source) && isDigit(rune(s.source[s.pos])) {
			s.digits()
		} else {
			s.pos = save
		}
	}
	if s.pos < len(s.source) && isIdentPart(s.peek()) {
		unitStart := s.pos
		for s.pos < len(s.source) && isIdentPart(s.peek()) {
			s.pos += utf8.RuneLen(s.peek())
		}
		text := s.source[start:s.pos]
		if _, ok := timespanUnits[s.source[unitStart:s.pos]]; ok && !strings.ContainsAny(text[:unitStart-start], "eE") {
			return Token{Kind: TokenTimespan, Span: newSpan(start, s.pos), Value: text}
		}
		return errorToken(newSpan(start, s.pos), "%q isn't a number", text)
	}
	return Token{Kind: TokenNumber, Span: newSpan(start, s.pos), Value: s.source[start:s.pos]}
}

func (s *scanner) digits() {
	for s.pos < len(s.source) && isDigit(rune(s.source[s.pos])) {
		s.pos++
	}
}

func (s *scanner) string() Token {
	start := s.pos
	value, end, msg := unquote(s.source, start)
	s.pos = end
	if msg != "" {
		return errorToken(newSpan(start, end), "%s", msg)
	}
	return Token{Kind: TokenString, Span: newSpan(start, end), Value: value}
}

func (s *scanner) quotedIdentifier() Token {
	start := s.pos
	value, end, msg := unquote(s.source, start+1)
	s.pos = end
	if msg != "" {
		return errorToken(newSpan(start, end), "%s", msg)
	}
	if end >= len(s.source) || s.source[end] != ']' {
		return errorToken(newSpan(start, end), "expected ] after the quoted name")
	}
	s.pos++
	return Token{Kind: TokenQuotedIdentifier, Span: newSpan(start, s.pos), Value: value}
}

func unquote(source string, start int) (string, int, string) {
	quote := source[start]
	var b strings.Builder
	pos := start + 1
	for pos < len(source) {
		c := source[pos]
		switch {
		case c == quote:
			return b.String(), pos + 1, ""
		case c == '\n':
			return "", pos, "a string can't span lines"
		case c == '\\':
			if pos+1 >= len(source) {
				return "", len(source), "unterminated string"
			}
			switch e := source[pos+1]; e {
			case '\\', '\'', '"':
				b.WriteByte(e)
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			default:
				return "", pos + 2, fmt.Sprintf("unknown escape \\%c", e)
			}
			pos += 2
		default:
			b.WriteByte(c)
			pos++
		}
	}
	return "", len(source), "unterminated string"
}

func isIdentStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r)
}

func isIdentPart(r rune) bool {
	return isIdentStart(r) || r == '$' || unicode.IsDigit(r)
}

func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}
