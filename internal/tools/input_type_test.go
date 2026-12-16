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

// Messenger's secure storage PIN is a password field; the browser must not
// fill the saved account password into it.
func TestPINFieldIsNotThePassword(t *testing.T) {
	pin := fieldFor(bridgev2.LoginInputDataField{Type: bridgev2.LoginInputFieldTypePassword, ID: "pin",
		Optional: true, Pattern: `^[0-9]{6}$`, MinLength: 6, MaxLength: 6})
	if pin.Type != "password" || pin.Autocomplete != "new-password" || pin.InputMode != "numeric" || pin.Required {
		t.Fatalf("PIN field: %+v", pin)
	}
	pw := fieldFor(bridgev2.LoginInputDataField{Type: bridgev2.LoginInputFieldTypePassword, ID: "password"})
	if pw.Autocomplete != "current-password" {
		t.Fatalf("password field: %+v", pw)
	}
}

func TestDigitsOnlyPattern(t *testing.T) {
	for pattern, want := range map[string]bool{
		`^[0-9]{6}$`:      true,
		`[0-9]{4,8}`:      true,
		`\d+`:             true,
		`^\d{6}$`:         true,
		`^[0-9a-z]{6}$`:   false,
		`^[A-Z][0-9]{5}$`: false,
		`^\d{3}-\d{3}$`:   false,
		``:                false,
	} {
		if digitsOnly.MatchString(pattern) != want {
			t.Errorf("digitsOnly(%q) = %v", pattern, !want)
		}
	}
}
