package command

import (
	"slices"
	"testing"
)

func TestKeysOfReadsEachKeyOfOneRead(t *testing.T) {
	for _, c := range []struct {
		read string
		want []pickerKey
	}{
		{"\x1b[A", []pickerKey{keyUp}},
		{"\x1bOB", []pickerKey{keyDown}},
		{"\x1b[1;2B", []pickerKey{keyDown}},
		{"\x1b[B\x1b[B\r", []pickerKey{keyDown, keyDown, keyEnter}},
		{"\r", []pickerKey{keyEnter}},
		{"\n", []pickerKey{keyEnter}},
		{"\x03", []pickerKey{keyCancel}},
		{"\x1b", []pickerKey{keyCancel}},
		{"\x1b\x1b", []pickerKey{keyCancel, keyCancel}},
		{"\x1b\r", []pickerKey{keyCancel, keyEnter}},
		{"\x1bx", []pickerKey{keyCancel}},
		{"\x1b[C\x1b[D", nil},
		{"x", nil},
	} {
		if got := keysOf([]byte(c.read)); !slices.Equal(got, c.want) {
			t.Errorf("keysOf(%q) = %v, want %v", c.read, got, c.want)
		}
	}
}
