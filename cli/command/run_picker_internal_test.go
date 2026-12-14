package command

import (
	"slices"
	"testing"
)

func TestKeysOfReadsEachKeyOfOneRead(t *testing.T) {
	for _, c := range []struct {
		read string
		full bool
		want []pickerKey
		cut  string
	}{
		{read: "\x1b[A", want: []pickerKey{keyUp}},
		{read: "\x1bOB", want: []pickerKey{keyDown}},
		{read: "\x1b[1;2B", want: []pickerKey{keyDown}},
		{read: "\x1b[B\x1b[B\r", want: []pickerKey{keyDown, keyDown, keyEnter}},
		{read: "\r", want: []pickerKey{keyEnter}},
		{read: "\n", want: []pickerKey{keyEnter}},
		{read: "\x03", want: []pickerKey{keyCancel}},
		{read: "\x1b", want: []pickerKey{keyCancel}},
		{read: "\x1b\x1b", want: []pickerKey{keyCancel, keyCancel}},
		{read: "\x1b\r", want: []pickerKey{keyCancel, keyEnter}},
		{read: "\x1bx", want: []pickerKey{keyCancel}},
		{read: "\x1b[C\x1b[D"},
		{read: "x"},
		{read: "\x1b[B\x1b", full: true, want: []pickerKey{keyDown}, cut: "\x1b"},
		{read: "\x1b[B\x1b[", want: []pickerKey{keyDown}, cut: "\x1b["},
		{read: "\x1b[1;2", cut: "\x1b[1;2"},
		{read: "\x1bO", full: true, cut: "\x1bO"},
	} {
		got, cut := keysOf([]byte(c.read), c.full)
		if !slices.Equal(got, c.want) || string(cut) != c.cut {
			t.Errorf("keysOf(%q, full %v) = %v, %q; want %v, %q", c.read, c.full, got, cut, c.want, c.cut)
		}
	}
}
