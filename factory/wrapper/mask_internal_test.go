package wrapper

import "testing"

func TestTheMaskHidesEachValue(t *testing.T) {
	m := newMask([]string{"tok", "tok_long", ""})
	for in, want := range map[string]string{
		"key tok_long and tok":    "key ******** and ***",
		`{"text":"tok_long end"}`: `{"text":"******** end"}`,
		"nothing here":            "nothing here",
	} {
		if got := string(m.bytes([]byte(in))); got != want {
			t.Errorf("mask of %q is %q, want %q", in, got, want)
		}
	}
	if got := string(newMask(nil).bytes([]byte("tok"))); got != "tok" {
		t.Errorf("a mask with no value changed %q", got)
	}
}
