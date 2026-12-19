package common

import (
	"math"
	"runtime"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/setting"
)

func TestOutputSensitiveMatcherMatchesAcrossChunksAndFraction(t *testing.T) {
	matcher := NewOutputSensitiveMatcher([]string{"系统提示词：请严格遵守这是一段很长的规则"}, 0.2)
	if matcher == nil {
		t.Fatal("matcher is nil")
	}
	if hit, _ := matcher.Scan("系统"); hit {
		t.Fatal("partial prefix should not match yet")
	}
	if hit, word := matcher.Scan("提示词：请严格遵守"); !hit || word == "" {
		t.Fatal("expected the configured fraction to match across chunks")
	}
}

func TestOutputSensitiveMatcherDisabledForEmptyPatterns(t *testing.T) {
	if matcher := NewOutputSensitiveMatcher(nil, 0.2); matcher != nil {
		t.Fatal("empty patterns must not enable scanning")
	}
}

func TestOutputSensitiveMatcherMatchIndexDoesNotSeedStreamingState(t *testing.T) {
	matcher := NewOutputSensitiveMatcher([]string{"秘密输出"}, 1)
	if index, _ := matcher.MatchIndex("前秘"); index != -1 {
		t.Fatalf("unexpected match index: %d", index)
	}
	if hit, _ := matcher.Scan("密输出"); hit {
		t.Fatal("MatchIndex must not mutate streaming pending state")
	}
	if index, word := matcher.MatchIndex("前秘密输出后"); index != 1 || word == "" {
		t.Fatalf("unexpected match: index=%d word=%q", index, word)
	}
}

func TestOutputSensitiveMatcherDisabledAndZeroValue(t *testing.T) {
	if m := NewOutputSensitiveMatcherForConfig(setting.OutputSensitiveConfig{Patterns: []string{"secret"}}); m != nil {
		t.Fatal("disabled config must not create a matcher")
	}
	if m := NewOutputSensitiveMatcher([]string{"", "\t\u3000"}, 1); m != nil {
		t.Fatal("blank patterns must not create a matcher")
	}
	var zero OutputSensitiveMatcher
	for _, m := range []*OutputSensitiveMatcher{nil, &zero} {
		m.Close()
		if hit, label := m.Scan("secret"); hit || label != "" {
			t.Fatalf("disabled Scan = (%v, %q)", hit, label)
		}
		if index, label := m.MatchIndex("secret"); index != -1 || label != "" {
			t.Fatalf("disabled MatchIndex = (%d, %q)", index, label)
		}
	}
}

func TestOutputSensitiveMatcherRatioAndEarliestRuneIndex(t *testing.T) {
	const pattern = "abcdefghijklmnop"
	for _, ratio := range []float64{0, -0.5, 1.01, math.Inf(1), math.Inf(-1)} {
		m := NewOutputSensitiveMatcher([]string{pattern}, ratio)
		if index, _ := m.MatchIndex("efghijkl"); index != -1 {
			t.Errorf("ratio %v should require the entire pattern", ratio)
		}
		if index, _ := m.MatchIndex(pattern); index != 0 {
			t.Errorf("ratio %v disabled a nonempty configuration", ratio)
		}
		m.Close()
	}
	for _, ratio := range []float64{0.5, math.NaN()} {
		m := NewOutputSensitiveMatcher([]string{"  ABCDEFGHIJKLMNOP\u3000", "short"}, ratio)
		// The later short hit must not conceal an earlier interior window.
		if index, label := m.MatchIndex("😀前EFGHIJKL short"); index != 2 || label != "matched" {
			t.Errorf("ratio %v: MatchIndex = (%d, %q)", ratio, index, label)
		}
	}
}

func TestOutputSensitiveMatcherGoStringBoundaries(t *testing.T) {
	// Simple lowercase: İ becomes i, not two code points. NUL is ordinary
	// text; neither the config wire format nor scanning uses C strings.
	m := NewOutputSensitiveMatcher([]string{"\u00a0İ界\x00好\u3000"}, 1)
	if index, _ := m.MatchIndex("前😀I界\x00好"); index != 2 {
		t.Fatalf("expected a rune offset of 2, got %d", index)
	}
	for _, fragment := range []string{"i", "界", "\x00", ""} {
		if hit, _ := m.Scan(fragment); hit {
			t.Fatalf("unexpected match on %q", fragment)
		}
	}
	if hit, _ := m.Scan("好"); !hit {
		t.Fatal("rune-aligned fragments should match, including across an empty fragment")
	}

	// Each Scan argument is a Go string in its own right. A truncated UTF-8
	// sequence at the end is replaced immediately, one rune per invalid byte.
	m = NewOutputSensitiveMatcher([]string{"\xff\xfe!"}, 1)
	if hit, _ := m.Scan("\xe4\xb8"); hit {
		t.Fatal("partial pattern matched")
	}
	if hit, _ := m.Scan("!"); !hit {
		t.Fatal("malformed byte replacements were not retained across chunks")
	}
	if index, _ := m.MatchIndex("😀\xf0\x9f!"); index != 1 {
		t.Fatalf("malformed bytes should each count as one rune, got %d", index)
	}
}

func TestOutputSensitiveMatcherCopyLifetimeAndStreamIsolation(t *testing.T) {
	newStream := func() *OutputSensitiveMatcher { return NewOutputSensitiveMatcher([]string{"abcdef"}, 1) }
	m := newStream()
	if m == nil {
		t.Fatal("matcher is nil")
	}
	if hit, _ := m.Scan("abc"); hit {
		t.Fatal("unexpected prefix match")
	}
	alias := *m
	m = nil
	runtime.GC() // the original wrapper must not own the copy's handle
	other := newStream()
	if hit, _ := other.Scan("def"); hit {
		t.Fatal("independent streams must not share pending text")
	}
	if hit, _ := alias.Scan("def"); !hit {
		t.Fatal("copy lost the original stream's pending text")
	}
	alias.Close()
	alias.Close()
	if index, label := alias.MatchIndex("clean"); index != 0 || label != "matched" {
		t.Fatalf("closed active matcher should block from the first rune: (%d, %q)", index, label)
	}
	if hit, _ := other.Scan("clean"); hit {
		t.Fatal("closing one stream closed another with the same config")
	}
	other.Close()
}

func TestOutputSensitiveMatcherConcurrentAliases(t *testing.T) {
	m := NewOutputSensitiveMatcher([]string{"secret"}, 1)
	if m == nil {
		t.Fatal("matcher is nil")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(alias OutputSensitiveMatcher) {
			defer wg.Done()
			for j := 0; j < 32; j++ {
				if hit, _ := alias.Scan("x"); hit {
					t.Error("unexpected hit on a clean stream")
					return
				}
				if index, _ := alias.MatchIndex("前SECRET"); index != 1 {
					t.Errorf("unexpected rune index: %d", index)
					return
				}
			}
		}(*m)
	}
	wg.Wait()
}
