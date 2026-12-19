package nexuscore

/*
#include "nexus_core.h"
*/
import "C"

import (
	"encoding/binary"
	"math"
	"runtime"
	"sync"
	"unicode/utf8"
	"unsafe"
)

// SensitiveMatcher is a single stream. Even value copies share the native
// owner, the stream state and its lock. A nil or zero-value matcher is disabled.
type SensitiveMatcher struct {
	owner *sensitiveOwner
}

type sensitiveOwner struct {
	// Rust scan borrows the handle mutably; exclude even read-only lookups
	// while it runs. A failure latches for this stream and all aliases.
	mu     sync.Mutex
	handle *C.NexusSensitiveMatcher
	failed bool
}

// NewSensitiveMatcher returns nil only for an empty/blank configuration. If
// native matching is unavailable for an active configuration, block output.
func NewSensitiveMatcher(words []string, ratio float64) *SensitiveMatcher {
	if len(words) == 0 {
		return nil
	}
	return newEncodedSensitiveMatcher(encodeSensitivePatterns(words), ratio)
}

func newEncodedSensitiveMatcher(data []byte, ratio float64) *SensitiveMatcher {
	if data != nil {
		var handle *C.NexusSensitiveMatcher
		status := C.nexus_sensitive_matcher_new(
			(*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(data))), C.size_t(len(data)),
			C.double(ratio), &handle,
		)
		runtime.KeepAlive(data)
		switch status {
		case 0: // valid configuration containing no effective patterns
			return nil
		case 1:
			if handle != nil {
				owner := &sensitiveOwner{handle: handle}
				runtime.SetFinalizer(owner, (*sensitiveOwner).close)
				return &SensitiveMatcher{owner: owner}
			}
		}
	}
	return &SensitiveMatcher{owner: &sensitiveOwner{failed: true}}
}

// Close frees the native stream. It is safe to call through any alias, even
// concurrently. Reusing a closed active stream must not let text through.
func (m *SensitiveMatcher) Close() {
	if m == nil || m.owner == nil {
		return
	}
	m.owner.close()
}

// Both explicit Close and finalization take the same release path. Holding
// the lock excludes all Go callers that could borrow the native handle.
func (o *sensitiveOwner) close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.handle != nil {
		runtime.SetFinalizer(o, nil)
		C.nexus_sensitive_matcher_free(o.handle)
		o.handle = nil
		o.failed = true
	}
}

// Wire format: u32 LE count, then a u32 LE byte length and raw Go string
// bytes for each pattern. Reject lengths that cannot be encoded or allocated.
func encodeSensitivePatterns(words []string) []byte {
	if uint64(len(words)) > math.MaxUint32 {
		return nil
	}
	size := 4
	for _, word := range words {
		if uint64(len(word)) > math.MaxUint32 || size > math.MaxInt-4 || len(word) > math.MaxInt-size-4 {
			return nil
		}
		size += 4 + len(word)
	}
	data := make([]byte, 0, size)
	data = binary.LittleEndian.AppendUint32(data, uint32(len(words)))
	for _, word := range words {
		data = binary.LittleEndian.AppendUint32(data, uint32(len(word)))
		data = append(data, word...)
	}
	return data
}

// Scan checks a fragment, including overlap with earlier fragments.
func (m *SensitiveMatcher) Scan(text string) bool {
	if m == nil || m.owner == nil || text == "" {
		return false
	}
	o := m.owner
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.failed {
		return true
	}
	status := C.nexus_sensitive_scan(o.handle,
		(*C.uint8_t)(unsafe.Pointer(unsafe.StringData(text))), C.size_t(len(text)))
	runtime.KeepAlive(text)
	runtime.KeepAlive(o) // the raw C handle does not keep its Go owner alive
	switch status {
	case 0:
		return false
	case 1:
		return true
	default:
		o.failed = true
		return true
	}
}

// MatchIndex checks a complete string without changing the streaming overlap.
// A native failure blocks from index zero, never by skipping the lookup.
func (m *SensitiveMatcher) MatchIndex(text string) int {
	if m == nil || m.owner == nil || text == "" {
		return -1
	}
	o := m.owner
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.failed {
		return 0
	}
	index := C.nexus_sensitive_match_index(o.handle,
		(*C.uint8_t)(unsafe.Pointer(unsafe.StringData(text))), C.size_t(len(text)))
	runtime.KeepAlive(text)
	runtime.KeepAlive(o)
	switch {
	case index == -1:
		return -1
	case index < 0 || (index > 0 && int64(index) >= int64(utf8.RuneCountInString(text))):
		// A corrupt result must not become an invalid slice bound in relays.
		o.failed = true
		return 0
	default:
		return int(index)
	}
}
