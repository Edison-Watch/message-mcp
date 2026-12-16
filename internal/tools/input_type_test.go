package tools

import (
	"testing"

	"maunium.net/go/mautrix/bridgev2"
)

// Identifiers show as typed so the user can check them; anything else,
// including fields with no declared type, stays masked.
func TestInputType(t *testing.T) {
	for typ, want := range map[bridgev2.LoginInputFieldType]string{
		bridgev2.LoginInputFieldTypeUsername:    "text",
		bridgev2.LoginInputFieldTypePhoneNumber: "tel",
		bridgev2.LoginInputFieldTypeEmail:       "email",
		bridgev2.LoginInputFieldTypePassword:    "password",
		bridgev2.LoginInputFieldType2FACode:     "password",
		bridgev2.LoginInputFieldTypeToken:       "password",
		"":                                      "password",
	} {
		if got := inputType(typ); got != want {
			t.Errorf("inputType(%q) = %q, want %q", typ, got, want)
		}
	}
}
