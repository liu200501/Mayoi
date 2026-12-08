package main

import (
	"encoding/json"
	"testing"

	"mayoi/internal/settings"
)

// The Ask AI box grows to the lines the settings name, six when they name
// none.
func TestAIInputLines(t *testing.T) {
	a := &app{settings: &settings.Settings{Prefs: settings.Default().Prefs}}
	if got := a.aiInputLines(); got != 6 {
		t.Errorf("unset: %d, want 6", got)
	}
	if err := a.settings.Prefs.Set("aiInputLines", json.RawMessage("12")); err != nil {
		t.Fatal(err)
	}
	if got := a.aiInputLines(); got != 12 {
		t.Errorf("set to 12: %d", got)
	}
}