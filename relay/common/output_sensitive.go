package common

import (
	"github.com/QuantumNous/new-api/native/nexuscore"
	"github.com/QuantumNous/new-api/setting"
)

const outputSensitiveMatchLabel = "matched"

// OutputSensitiveMatcher tracks one output stream. Value copies refer to the
// same stream; construct another matcher for an independent stream.
type OutputSensitiveMatcher nexuscore.SensitiveMatcher

func NewOutputSensitiveMatcherForConfig(config setting.OutputSensitiveConfig) *OutputSensitiveMatcher {
	if !config.Enabled {
		return nil
	}
	return NewOutputSensitiveMatcher(config.Patterns, config.MatchRatio())
}

func NewOutputSensitiveMatcher(words []string, minMatchRatio float64) *OutputSensitiveMatcher {
	return (*OutputSensitiveMatcher)(nexuscore.NewSensitiveMatcher(words, minMatchRatio))
}

// Close releases the stream for all copies. It is nil-safe and idempotent.
// A closed active matcher blocks nonempty output if used again.
func (m *OutputSensitiveMatcher) Close() { (*nexuscore.SensitiveMatcher)(m).Close() }

func (m *OutputSensitiveMatcher) Scan(text string) (bool, string) {
	if (*nexuscore.SensitiveMatcher)(m).Scan(text) {
		return true, outputSensitiveMatchLabel
	}
	return false, ""
}

// MatchIndex returns the first matching rune index, or -1. This lookup does
// not add the text to the stream. A native error blocks from the first rune.
func (m *OutputSensitiveMatcher) MatchIndex(text string) (int, string) {
	index := (*nexuscore.SensitiveMatcher)(m).MatchIndex(text)
	if index < 0 {
		return -1, ""
	}
	return index, outputSensitiveMatchLabel
}
