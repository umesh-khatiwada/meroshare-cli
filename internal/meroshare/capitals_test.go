package meroshare

import (
	"strings"
	"testing"
)

var testCaps = []Capital{
	{ID: 174, Code: "13700", Name: "ALPHA CAPITAL LIMITED"},
	{ID: 128, Code: "13200", Name: "BETA SECURITIES PRIVATE LIMITED"},
	{ID: 129, Code: "12300", Name: "GAMMA SECURITIES PRIVATE LIMITED"},
}

func TestResolveCapital(t *testing.T) {
	for q, want := range map[string]int{"13700": 174, "128": 128, "gamma": 129, " alpha ": 174} {
		got, err := ResolveCapital(testCaps, q)
		if err != nil || got.ID != want {
			t.Errorf("ResolveCapital(%q) = %d, %v; want %d", q, got.ID, err, want)
		}
	}
	if _, err := ResolveCapital(testCaps, "securities"); err == nil || !strings.Contains(err.Error(), "matches 2") {
		t.Errorf("ambiguous: err = %v", err)
	}
	for _, q := range []string{"nope", "", "  "} {
		if _, err := ResolveCapital(testCaps, q); err == nil {
			t.Errorf("ResolveCapital(%q): expected error", q)
		}
	}
}
