package common

import "github.com/QuantumNous/new-api/setting"

// SanitizeOutputSensitiveJSONForConfig owns the matcher for one response.
func SanitizeOutputSensitiveJSONForConfig(data []byte, config setting.OutputSensitiveConfig, stripThinking bool) ([]byte, bool, string, error) {
	matcher := NewOutputSensitiveMatcherForConfig(config)
	defer matcher.Close()
	return SanitizeOutputSensitiveJSONWithThinkingPolicy(data, matcher, stripThinking)
}

// OutputSensitiveStreams owns the independent matcher tails for the paths in
// one response. The caller serializes fragment processing and closes the group
// after the last fragment, including any buffered final frames.
type OutputSensitiveStreams struct {
	config setting.OutputSensitiveConfig
	paths  map[string]*OutputSensitiveMatcher
}

func NewOutputSensitiveStreams(config setting.OutputSensitiveConfig) *OutputSensitiveStreams {
	if !config.Enabled || len(config.Patterns) == 0 {
		return nil
	}
	return &OutputSensitiveStreams{config: config, paths: make(map[string]*OutputSensitiveMatcher)}
}

func (s *OutputSensitiveStreams) Scan(fragment OutputSensitiveTextFragment) bool {
	if s == nil || !s.config.Enabled || fragment.Text == "" {
		return false
	}
	if s.paths == nil { // closed active stream
		return true
	}
	matcher, ok := s.paths[fragment.Path]
	if !ok {
		matcher = NewOutputSensitiveMatcherForConfig(s.config)
		s.paths[fragment.Path] = matcher
	}
	hit, _ := matcher.Scan(fragment.Text)
	return hit
}

func (s *OutputSensitiveStreams) Close() {
	if s == nil {
		return
	}
	for _, matcher := range s.paths {
		matcher.Close()
	}
	s.paths = nil
}
