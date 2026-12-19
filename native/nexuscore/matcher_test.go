//go:build cgo

package nexuscore

import (
	"sync"
	"testing"
)

func TestMatcherConstructionFailuresBlockOutput(t *testing.T) {
	// nil represents an encoding failure; the next buffer claims a pattern
	// but is missing its length. Neither is a valid empty configuration.
	for _, data := range [][]byte{nil, {1, 0, 0, 0}} {
		m := newEncodedSensitiveMatcher(data, 1)
		if m == nil || !m.Scan("visible") || m.MatchIndex("visible") != 0 {
			t.Fatal("configuration failure must block nonempty output")
		}
		if m.Scan("") || m.MatchIndex("") != -1 {
			t.Fatal("an empty fragment is never output")
		}
	}
}

func TestMatcherConcurrentCloseInvalidatesAliases(t *testing.T) {
	m := NewSensitiveMatcher([]string{"secret"}, 1)
	if m == nil || m.owner.handle == nil {
		t.Fatal("expected a live native matcher")
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(alias SensitiveMatcher) {
			defer wg.Done()
			<-start
			for j := 0; j < 16; j++ {
				alias.Scan("clean")
				alias.MatchIndex("clean")
			}
			alias.Close()
		}(*m)
	}
	close(start)
	m.Close()
	wg.Wait()
	m.Close()
	if m.owner.handle != nil || !m.Scan("clean") || m.MatchIndex("clean") != 0 {
		t.Fatal("a closed handle was retained or allowed output")
	}
}

func TestMatcherNativeErrorsLatchAcrossAliases(t *testing.T) {
	// A nil native handle returns a distinct error from a successful scan
	// with no hit. Exercise both status mappings at the actual C boundary.
	for _, scanFirst := range []bool{true, false} {
		m := &SensitiveMatcher{owner: &sensitiveOwner{}}
		alias := *m
		if scanFirst {
			if !m.Scan("visible") {
				t.Fatal("native scan failure was allowed through")
			}
		} else if m.MatchIndex("visible") != 0 {
			t.Fatal("native lookup failure was allowed through")
		}
		if !alias.owner.failed || !alias.Scan("visible") || alias.MatchIndex("visible") != 0 {
			t.Fatal("an alias forgot the stream failure")
		}
	}
}
