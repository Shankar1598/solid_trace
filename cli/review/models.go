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

	"github.com/solidtrace/cli/dispatcherapi"
)

var defaultModels = []struct {
	role  string
	value any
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

type RoleModel struct {
	Role, Model, Effort string
}

func (r RoleModel) String() string {
	return strings.TrimSpace(r.Role + " " + r.Model + " " + r.Effort)
}

type Inherit struct {
	Alias, Effort string
}

func ReviewModels(config string, s Inherit) ([]RoleModel, []string) {
	if !slices.Contains(dispatcherapi.Efforts, s.Effort) {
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

type setting struct {
	model, effort string
	atLeast       bool
}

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
			(s.effort != "" || s.atLeast) && !slices.Contains(dispatcherapi.Efforts, s.effort) {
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
		if slices.Index(dispatcherapi.Efforts, s.Effort) > slices.Index(dispatcherapi.Efforts, v.effort) {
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

var modelAlias = regexp.MustCompile(`claude-(?:[0-9]+-)*(opus|sonnet|haiku|fable)\b`)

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
