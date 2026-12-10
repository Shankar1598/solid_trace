package auth

import (
	"testing"
	"time"
)

func TestCheckRefusesConsolesFactoryToken(t *testing.T) {
	tokens := &Tokens{}

	for _, secret := range []string{"stc_eyJfcmFpbHMiOnsiZGF0YSI6eyJ1c2VyX2lkIjoxfX19--abc", "stc_"} {
		token, ok, err := tokens.Check(secret, time.Now())
		if ok || err != nil || token.ID != 0 {
			t.Errorf("Check(%q) = %+v, %v, %v; want no token, false, nil", secret, token, ok, err)
		}
	}
}
