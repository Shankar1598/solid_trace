package command

import (
	"strings"
	"testing"
)

func TestTheSessionStartContextOfNoSignInRowSaysNotSignedIn(t *testing.T) {
	h := home{}
	h.keepDefaultSignIn()
	var text strings.Builder
	h.write(&text)
	if !strings.Contains(text.String(), "signed_in: no") {
		t.Errorf("the context:\n%s\nwant signed_in: no", text.String())
	}
}
