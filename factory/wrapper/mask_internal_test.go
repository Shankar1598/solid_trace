package wrapper

import "testing"

// The mask finds a value as it is and as a JSON string has it, and keeps
// the length: each byte becomes '*'. When one value has another in it,
// the whole longer value is masked.
func TestTheMaskHidesEachValueAsItIsAndInAJSONString(t *testing.T) {
	m := newMask([]string{"tok", `a"b\c`, "tok_long", ""})
	for in, want := range map[string]string{
		"key tok_long and tok":   "key ******** and ***",
		`a"b\c`:                  "*****",
		`{"text":"a\"b\\c end"}`: `{"text":"******* end"}`,
		"nothing here":           "nothing here",
	} {
		if got := string(m.bytes([]byte(in))); got != want {
			t.Errorf("mask of %q is %q, want %q", in, got, want)
		}
	}
	if got := string(newMask(nil).bytes([]byte("tok"))); got != "tok" {
		t.Errorf("a mask with no value changed %q", got)
	}
}
