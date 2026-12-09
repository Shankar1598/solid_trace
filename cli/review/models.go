package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// defaultModels are the roles of the review skills with their default
// values, in the order that review models prints them. Each value is a
// model alias or inherit, and an optional effort. deep-review is a list:
// one value for each adversary. code-review's models.md shows this table.
var defaultModels = []struct {
	role  string
	value any // a string, or a []string for deep-review
}{
	{"bugs-and-spec", "inherit high+"},
	{"tests", "inherit"},
	{"code-quality", "sonnet high"},
	{"verifier", "inherit"},
	{"ha-and-infrastructure", "inherit"},
	{"security", "inherit"},
	{"deep-review", []string{"opus xhigh", "opus xhigh", "opus xhigh"}},
	{"record", "sonnet medium"},
	{"sessions", "haiku"},
	{"acceptance", "sonnet high"},
}

// RoleModel is the model and the effort of one role, or of one adversary
// of deep-review (deep-review[1] and on). Model is inherit when the
// session's alias is not known. Effort is "" only for the sessions role
// with no effort in its value.
type RoleModel struct {
	Role, Model, Effort string
}

func (r RoleModel) String() string {
	return strings.TrimSpace(r.Role + " " + r.Model + " " + r.Effort)
}

// Inherit is the model alias ("" when it is not known) and the effort of
// the session that runs the review, for inherit. An effort that is not
// one of the levels, such as "", is high.
type Inherit struct {
	Alias, Effort string
}

// ReviewModels gives the model and the effort of each role: its value in
// the [models] table of the review.toml text config, else its default. A
// value that is not valid gives the default, with a problem. inherit is
// the session's alias and, when the value has no effort, its effort. An
// effort with +, such as high+, is that effort or the session's, the
// higher of the two. A model with no effort runs at high, but the sessions
// role gets an effort only from its value.
func ReviewModels(config string, s Inherit) ([]RoleModel, []string) {
	if !slices.Contains(blockEfforts, s.Effort) {
		s.Effort = "high"
	}
	set, problems := modelsTable(config)
	var out []RoleModel
	for _, d := range defaultModels {
		values, _ := parseSettings(d.value)
		_, list := d.value.([]string)
		if v, ok := set[d.role]; ok {
			delete(set, d.role)
			_, isList := v.([]string)
			if given, ok := parseSettings(v); ok && isList == list {
				values = given
			} else {
				problems = append(problems, fmt.Sprintf("%s = %s is not valid: %s uses its default %s", d.role, tomlText(v), d.role, tomlText(d.value)))
			}
		}
		for i, v := range values {
			role := d.role
			if list {
				role = fmt.Sprintf("%s[%d]", d.role, i+1)
			}
			out = append(out, v.resolve(role, d.role == "sessions", s))
		}
	}
	for _, role := range sortedKeys(set) {
		problems = append(problems, fmt.Sprintf("%s is not a role: its line has no effect", role))
	}
	return out, problems
}

// setting is one value of a role: a model alias or inherit, and an effort
// ("" when the value has none). atLeast is the + of an effort such as
// high+: the session's effort when it is higher.
type setting struct {
	model, effort string
	atLeast       bool
}

// parseSettings gives the settings of a role's value: a string, or a list
// of one or more strings. ok is false when a setting is not valid.
func parseSettings(v any) (settings []setting, ok bool) {
	values, isList := v.([]string)
	if text, isText := v.(string); isText {
		values = []string{text}
	} else if !isList || len(values) == 0 {
		return nil, false
	}
	for _, value := range values {
		var s setting
		f := strings.Fields(value)
		switch len(f) {
		case 2:
			s.effort, s.atLeast = strings.CutSuffix(f[1], "+")
			fallthrough
		case 1:
			s.model = f[0]
		default:
			return nil, false
		}
		if s.model != "inherit" && !slices.Contains(blockModels, s.model) ||
			(s.effort != "" || s.atLeast) && !slices.Contains(blockEfforts, s.effort) {
			return nil, false
		}
		settings = append(settings, s)
	}
	return settings, true
}

func (v setting) resolve(role string, effortOnlyFromValue bool, s Inherit) RoleModel {
	r := RoleModel{role, v.model, v.effort}
	if v.model == "inherit" && s.Alias != "" {
		r.Model = s.Alias
	}
	switch {
	case v.atLeast:
		if slices.Index(blockEfforts, s.Effort) > slices.Index(blockEfforts, v.effort) {
			r.Effort = s.Effort
		}
	case v.effort != "" || effortOnlyFromValue:
	case v.model == "inherit":
		r.Effort = s.Effort
	default:
		r.Effort = "high"
	}
	return r
}

// SessionAlias is the model alias (opus, sonnet, haiku or fable) of the
// latest assistant line of a transcript, or "" when no line has one.
func SessionAlias(transcript io.Reader) (string, error) {
	var alias string
	err := eachLine(transcript, func(l line) {
		if l.Type != "assistant" {
			return
		}
		var m message
		if json.Unmarshal(l.Message, &m) != nil {
			return
		}
		if a := modelAlias.FindStringSubmatch(m.Model); a != nil {
			alias = a[1]
		}
	})
	return alias, err
}

// modelAlias finds the alias in a model id, such as claude-opus-5-5.
var modelAlias = regexp.MustCompile(`claude-(?:[0-9]+-)*(opus|sonnet|haiku|fable)\b`)

// modelsTable reads the keys of the [models] table of a TOML text. A
// value is a string, a list of strings, or a tomlOther. It reads only
// the TOML that review.toml uses; a line of the table that it cannot
// read is a problem.
func modelsTable(text string) (map[string]any, []string) {
	set := map[string]any{}
	var problems []string
	table := ""
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		l := strings.TrimSpace(withoutComment(lines[i]))
		switch {
		case l == "":
			continue
		case strings.HasPrefix(l, "["):
			table = strings.Trim(l, "[] \t")
			continue
		case table != "models":
			continue
		}
		key, value, ok := strings.Cut(l, "=")
		key = strings.Trim(strings.TrimSpace(key), `"'`)
		value = strings.TrimSpace(value)
		// A list can go on over more lines, up to its closing bracket.
		for ok && strings.HasPrefix(value, "[") && !strings.HasSuffix(value, "]") && i+1 < len(lines) {
			i++
			value = strings.TrimSpace(value + " " + withoutComment(lines[i]))
		}
		v, err := tomlValue(value)
		if !ok || key == "" || err != nil {
			problems = append(problems, fmt.Sprintf("line %d: cannot read %q", i+1, l))
			continue
		}
		set[key] = v
	}
	return set, problems
}

// tomlOther is a TOML value that is not a string or a list of strings,
// such as a number.
type tomlOther string

func tomlValue(s string) (any, error) {
	switch {
	case s == "":
		return nil, errors.New("no value")
	case strings.HasPrefix(s, `"`) || strings.HasPrefix(s, "'"):
		v, after, err := tomlString(s)
		if err == nil && strings.TrimSpace(after) != "" {
			err = errors.New("text after the string")
		}
		return v, err
	case !strings.HasPrefix(s, "["):
		return tomlOther(s), nil
	case !strings.HasSuffix(s, "]"):
		return nil, errors.New("no closing bracket")
	}
	list := []string{}
	rest := strings.TrimSpace(s[1 : len(s)-1])
	for rest != "" {
		v, after, err := tomlString(rest)
		if err != nil {
			return tomlOther(s), nil
		}
		list = append(list, v)
		rest = strings.TrimSpace(after)
		if rest != "" {
			comma, ok := strings.CutPrefix(rest, ",")
			if !ok {
				return nil, errors.New("no comma")
			}
			rest = strings.TrimSpace(comma)
		}
	}
	return list, nil
}

// tomlString reads the string at the start of s, and gives the text after
// it.
func tomlString(s string) (string, string, error) {
	if strings.HasPrefix(s, "'") {
		end := strings.IndexByte(s[1:], '\'')
		if end < 0 {
			return "", "", errors.New("no closing quote")
		}
		return s[1 : end+1], s[end+2:], nil
	}
	if !strings.HasPrefix(s, `"`) {
		return "", "", errors.New("not a string")
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			v, err := strconv.Unquote(s[:i+1])
			return v, s[i+1:], err
		}
	}
	return "", "", errors.New("no closing quote")
}

// withoutComment is a line with no # comment. A # in a string stays.
func withoutComment(l string) string {
	var quote byte
	for i := 0; i < len(l); i++ {
		switch c := l[i]; {
		case quote == 0 && c == '#':
			return l[:i]
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		case quote == '"' && c == '\\':
			i++
		case c == quote:
			quote = 0
		}
	}
	return l
}

func tomlText(v any) string {
	switch v := v.(type) {
	case string:
		return strconv.Quote(v)
	case []string:
		q := make([]string, len(v))
		for i, s := range v {
			q[i] = strconv.Quote(s)
		}
		return "[" + strings.Join(q, ", ") + "]"
	}
	return fmt.Sprint(v)
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
