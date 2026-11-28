package billingexpr

import (
	"strings"
	"testing"
)

func TestValidateSyntaxDoesNotEvaluateOrPopulateCache(t *testing.T) {
	cacheMu.RLock()
	before := make(map[string]*cachedEntry, len(cache))
	for key, entry := range cache {
		before[key] = entry
	}
	cacheMu.RUnlock()

	for _, test := range []struct {
		name    string
		source  string
		wantErr bool
	}{
		{"billing environment", `v1:tier("default", p + c + cc12h) + call(0.125)`, false},
		{"runtime value unavailable", `float(param("integrity_probe"))`, false},
		{"invalid syntax", `v1:p + (`, true},
		{"invalid type", `v1:header("test") + 1`, true},
		{"bounded source", strings.Repeat(" ", (1<<20)+1), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateSyntax(test.source)
			if (err != nil) != test.wantErr {
				t.Fatalf("syntax error = %t, want %t", err != nil, test.wantErr)
			}
		})
	}
	cacheMu.RLock()
	defer cacheMu.RUnlock()
	if len(before) != len(cache) {
		t.Fatalf("inspection changed cache size: %d -> %d", len(before), len(cache))
	}
	for key, entry := range before {
		if cache[key] != entry {
			t.Fatal("inspection replaced a production cache entry")
		}
	}
}
