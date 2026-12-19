package common

import (
	"testing"

	"github.com/QuantumNous/new-api/setting"
)

func TestOutputSensitiveStreamsIsolatePathsAndRequests(t *testing.T) {
	config := setting.OutputSensitiveConfig{Enabled: true, MatchPercent: 100, Patterns: []string{"秘密输出"}}
	a, b := NewOutputSensitiveStreams(config), NewOutputSensitiveStreams(config)
	defer a.Close()
	defer b.Close()
	prefix := OutputSensitiveTextFragment{Path: "choice:0", Text: "秘密"}
	suffix := OutputSensitiveTextFragment{Path: "choice:0", Text: "输出"}
	if a.Scan(prefix) || a.Scan(OutputSensitiveTextFragment{Path: "choice:1", Text: suffix.Text}) || b.Scan(suffix) {
		t.Fatal("matched across choices or requests")
	}
	if !a.Scan(suffix) {
		t.Fatal("lost the prefix on the original choice when another choice was scanned")
	}
	a.Close()
	if !a.Scan(OutputSensitiveTextFragment{Path: "new", Text: "clean"}) {
		t.Fatal("a closed active group must not reopen even on a new path")
	}
	if b.Scan(prefix) || !b.Scan(suffix) {
		t.Fatal("closing the first request affected the second request")
	}
}
