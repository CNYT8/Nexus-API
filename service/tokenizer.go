package service

import (
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/native/nexuscore"
)

type tokenEncoder interface {
	Count(string) (int, error)
}

// InitTokenEncoders fails at startup if the required default vocabulary cannot load.
func InitTokenEncoders() {
	if !nexuscore.InitTokenizer() {
		common.FatalLog("cannot initialize the required Rust token encoder")
	}
	common.SysLog("Rust token encoder initialized")
}

func getTokenEncoder(model string) tokenEncoder {
	return nexuscore.Encoder(model)
}

func getTokenNum(encoder tokenEncoder, text string) int {
	if text == "" {
		return 0
	}
	if encoder == nil {
		encoder = getTokenEncoder("")
	}
	n, err := encoder.Count(text)
	if err != nil || n <= 0 {
		// An individual count failure must not turn nonempty input into free usage.
		return utf8.RuneCountInString(text)
	}
	return n
}
