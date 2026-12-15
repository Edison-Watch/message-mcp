package tools

import (
	"testing"

	"maunium.net/go/mautrix/bridgev2"
)

// LinkedIn's password flow asks the user to pick a verification method; the
// connector accepts only the exact option value, so the agent must see them.
func TestSelectFieldListsOptions(t *testing.T) {
	step := &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, UserInputParams: &bridgev2.LoginUserInputParams{
		Fields: []bridgev2.LoginInputDataField{{ID: "action", Type: bridgev2.LoginInputFieldTypeSelect,
			Options: []bridgev2.LoginInputOption{{Value: "Approve in LinkedIn app"}, {Value: "Use a code"}}}},
	}}
	out := describeStep("linkedin", step, nil)
	fields := out["fields"].([]map[string]any)
	opts, ok := fields[0]["options"].([]map[string]string)
	if !ok || len(opts) != 2 || opts[0]["value"] != "Approve in LinkedIn app" || opts[1]["value"] != "Use a code" {
		t.Fatalf("options missing: %v", fields[0])
	}
}
