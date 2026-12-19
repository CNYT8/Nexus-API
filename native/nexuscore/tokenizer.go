package nexuscore

/*
#include "nexus_core.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

var errTokenCount = errors.New("Rust tokenizer could not count input")

// InitTokenizer preloads the default vocabulary; other vocabularies are lazy.
func InitTokenizer() bool { return C.nexus_tokenizer_init() == 0 }

// Encoder identifies a model. Underlying encoders are shared inside Rust.
type Encoder string

func (model Encoder) Count(text string) (int, error) {
	if text == "" {
		return 0, nil
	}
	// Rust borrows the two byte slices for this call only; it retains neither.
	n := C.nexus_token_count(
		(*C.uint8_t)(unsafe.Pointer(unsafe.StringData(string(model)))), C.size_t(len(model)),
		(*C.uint8_t)(unsafe.Pointer(unsafe.StringData(text))), C.size_t(len(text)),
	)
	if n < 0 || int64(int(n)) != int64(n) {
		return 0, errTokenCount
	}
	return int(n), nil
}
