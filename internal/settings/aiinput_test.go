package settings

import (
	"encoding/json"
	"testing"
)

// The Ask AI input lines is a preference the settings window reads and
// writes, and a number the box grows to.
func TestAIInputLinesPreference(t *testing.T) {
	p := Default().Prefs
	if got := string(p.Raw("aiInputLines")); got != "0" {
		t.Errorf("default aiInputLines is %s, want 0", got)
	}
	if err := p.Set("aiInputLines", json.RawMessage("12")); err != nil {
		t.Fatal(err)
	}
	if got := string(p.Raw("aiInputLines")); got != "12" {
		t.Errorf("after set, aiInputLines is %s, want 12", got)
	}
	f, ok := FieldOf("aiInputLines")
	if !ok {
		t.Fatal("aiInputLines is no preference")
	}
	if f.Kind != KindNumber || f.Min != 1 || f.Max != 20 || f.Step != 1 {
		t.Errorf("aiInputLines is %+v", f)
	}
}