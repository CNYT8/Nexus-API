package service

import (
	"errors"
	"strings"
	"testing"
)

func TestGetTokenNumKnownCounts(t *testing.T) {
	// Fixed vectors from tiktoken-go/tokenizer v0.6.2, not values computed by
	// the replacement. These distinguish cl100k/o200k and r50k/p50k.
	const word = "supercalifragilistic"
	for _, tt := range []struct {
		model, text string
		want        int
	}{
		{"gpt-4", word, 7}, {"gpt-3.5-turbo", word, 7},
		{"gpt-4o", word, 6}, {"ft:GPT-4o:org:example", word, 6},
		{"FT:gpt-4o", word, 7}, {"unknown", word, 7},
		{"davinci", "hello   world", 4}, {"text-davinci-003", "hello   world", 3},
		{"text-davinci-edit-001", "hello   world", 3}, {"gpt-4o", "", 0},
	} {
		if got := getTokenNum(getTokenEncoder(tt.model), tt.text); got != tt.want {
			t.Errorf("count(%q, %q) = %d, want %d", tt.model, tt.text, got, tt.want)
		}
	}
	if got := getTokenNum(nil, "hello"); got != 1 {
		t.Errorf("nil encoder: got %d, want 1", got)
	}
}

func TestCountTextTokenPreservesModelRouting(t *testing.T) {
	const text = "supercalifragilistic"
	if got := CountTextToken(text, "gpt-4o"); got != 6 {
		t.Errorf("OpenAI-compatible route: got %d, want 6", got)
	}
	const other = "claude-3-7-sonnet"
	if got, want := CountTextToken(text, other), EstimateTokenByModel(other, text); got != want {
		t.Errorf("non-OpenAI route: got %d, want existing estimate %d", got, want)
	}
}

type stubTokenEncoder struct {
	n   int
	err error
}

func (s stubTokenEncoder) Count(string) (int, error) { return s.n, s.err }

func TestGetTokenNumCountError(t *testing.T) {
	for _, result := range []stubTokenEncoder{{err: errors.New("count failed")}, {n: -1}, {n: 0}} {
		if got := getTokenNum(result, "a文\xff"); got != 3 {
			t.Errorf("failure estimate for %+v: got %d, want 3 runes", result, got)
		}
	}
}

func BenchmarkCountTextToken(b *testing.B) {
	for _, tt := range []struct{ name, text string }{
		{"short", "hello world"},
		{"mixed", strings.Repeat("订单 1234 confirmed.\n", 100)},
		{"long-run", strings.Repeat("a", 65*1024)},
	} {
		b.Run(tt.name, func(b *testing.B) {
			CountTextToken(tt.text, "gpt-4o") // warm the vocabulary outside the timed loop
			b.ReportAllocs()
			b.SetBytes(int64(len(tt.text)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				CountTextToken(tt.text, "gpt-4o")
			}
		})
	}
}
