package review

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestReviewModelsGivesTheDefaultForEachValueThatIsNotValid(t *testing.T) {
	for _, value := range []string{`""`, `"opus high max"`, `"gpt"`, `"opus HIGH"`, `[]`, `["opus", 2]`, `true`, `"opus +"`, `"opus high++"`, `"opus +high"`} {
		roles, problems := ReviewModels("[models]\ncode-quality = "+value+"\ndeep-review = "+value+"\n", Inherit{"opus", "low"})
		if roles[2] != (RoleModel{"code-quality", "sonnet", "high"}) || roles[6] != (RoleModel{"deep-review[1]", "opus", "xhigh"}) || len(problems) != 2 {
			t.Errorf("%s: %v %v", value, roles, problems)
		}
	}
}

func TestAnEffortWithAPlusIsTheSessionsEffortWhenItIsHigher(t *testing.T) {
	for _, c := range []struct{ session, bugs, tests string }{
		{"low", "high", "medium"},
		{"medium", "high", "medium"},
		{"high", "high", "high"},
		{"xhigh", "xhigh", "xhigh"},
		{"max", "max", "max"},
		{"", "high", "high"},
	} {
		roles, problems := ReviewModels("[models]\ntests = \"sonnet medium+\"\n", Inherit{"opus", c.session})
		if roles[0] != (RoleModel{"bugs-and-spec", "opus", c.bugs}) || roles[1] != (RoleModel{"tests", "sonnet", c.tests}) || len(problems) != 0 {
			t.Errorf("session effort %q: %v %v", c.session, roles[:2], problems)
		}
	}
}

func TestModelsMdShowsTheDefaultModels(t *testing.T) {
	data, err := os.ReadFile("../plugin/skills/code-review/models.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	want := map[string]any{}
	var roles []string
	for _, d := range defaultModels {
		want[d.role] = d.value
		roles = append(roles, d.role)
	}

	_, block, _ := strings.Cut(text, "```toml\n")
	block, _, _ = strings.Cut(block, "```")
	got, problems := modelsTable(block)
	if len(problems) > 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("the toml of models.md: %v %v\nwant %v", got, problems, want)
	}

	row := regexp.MustCompile("(?m)^\\| `([a-z-]+)` \\| `([^`]+)` \\|")
	var tableRoles []string
	for _, m := range row.FindAllStringSubmatch(text, -1) {
		tableRoles = append(tableRoles, m[1])
		v, err := tomlValue(m[2])
		if _, quoted := v.([]string); !quoted {
			v, err = m[2], nil
		}
		if err != nil || !reflect.DeepEqual(v, want[m[1]]) {
			t.Errorf("the table of models.md: %s is %s, want %s", m[1], m[2], tomlText(want[m[1]]))
		}
	}
	if !reflect.DeepEqual(tableRoles, roles) {
		t.Errorf("the table of models.md has the roles %v, want %v", tableRoles, roles)
	}
}
