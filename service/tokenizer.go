package service

import (
	"context"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/tiktoken-go/tokenizer"
	"github.com/tiktoken-go/tokenizer/codec"
)

const (
	// tokenizerDenseChunkBytes bounds the maximum contiguous chunk passed to
	// tiktoken-go when no natural whitespace/newline boundary is found.
	// tiktoken-go's (*Codec).mergePairs degrades to O(L^2) time and 16*L memory
	// on a single unsplit regex piece; capping dense chunks to 2 KiB bounds
	// worst-case per-chunk work to a few milliseconds and ~32 KiB.
	tokenizerDenseChunkBytes = 2 * 1024

	// tokenizerMaxChunkBytes is the upper bound when scanning for an exact
	// natural pre-tokenization boundary (' ' after printable non-space ASCII, or
	// '\n' before ASCII alphanumeric) so normal prose/code retains exact counts.
	tokenizerMaxChunkBytes = 4 * 1024

	// tokenizerFallbackThresholdBytes switches oversized OpenAI payloads from
	// tiktoken-go to the linear O(N) estimator, keeping worst-case large-body
	// pre-consume estimation in milliseconds.
	tokenizerFallbackThresholdBytes = 512 * 1024

	// tokenizerFallbackMinBytesPerToken prevents multi-megabyte uninterrupted
	// single-word runs from underestimating to ~1-2 tokens during O(N) fallback.
	tokenizerFallbackMinBytesPerToken = 32
)

// defaultTokenEncoder is lazily or eagerly initialized once via defaultTokenEncoderOnce.
var (
	defaultTokenEncoder     tokenizer.Codec
	defaultTokenEncoderOnce sync.Once
)

// tokenEncoderMap is used to store token encoders for different models
var tokenEncoderMap = make(map[string]tokenizer.Codec)

// tokenEncoderMutex protects tokenEncoderMap for concurrent access
var tokenEncoderMutex sync.RWMutex

// tokenizerChunkHook is an optional unit-test hook invoked before each chunk.
var tokenizerChunkHook func()

func ensureDefaultTokenEncoder() tokenizer.Codec {
	defaultTokenEncoderOnce.Do(func() {
		defaultTokenEncoder = codec.NewCl100kBase()
	})
	return defaultTokenEncoder
}

func InitTokenEncoders() {
	common.SysLog("initializing token encoders")
	ensureDefaultTokenEncoder()
	common.SysLog("token encoders initialized")
}

func getTokenEncoder(model string) tokenizer.Codec {
	// The upstream tokenizer package intentionally keeps its model table
	// conservative.  GPT-5.6's public aliases are semantically GPT-5 models,
	// so resolve them to the package's official GPT-5 entry before calling
	// ForModel.  This makes the mapping explicit and prevents these aliases
	// from falling through to the cl100k default.
	modelForTokenizer := canonicalTokenizerModel(model)
	// First, try to get the encoder from cache with read lock
	tokenEncoderMutex.RLock()
	if encoder, exists := tokenEncoderMap[model]; exists && encoder != nil {
		tokenEncoderMutex.RUnlock()
		return encoder
	}
	tokenEncoderMutex.RUnlock()

	// If not in cache, create new encoder with write lock
	tokenEncoderMutex.Lock()
	defer tokenEncoderMutex.Unlock()

	// Double-check if another goroutine already created the encoder
	if encoder, exists := tokenEncoderMap[model]; exists && encoder != nil {
		return encoder
	}

	// Create new encoder
	modelCodec, err := tokenizer.ForModel(tokenizer.Model(modelForTokenizer))
	if err != nil {
		// Keep the historical fallback for genuinely unknown models. The known
		// GPT-5.6 aliases above always resolve through ForModel("gpt-5") and
		// therefore never take this branch in normal operation.
		// Cache the default encoder for this model to avoid repeated failures
		fallback := ensureDefaultTokenEncoder()
		tokenEncoderMap[model] = fallback
		return fallback
	}

	// Cache the new encoder
	tokenEncoderMap[model] = modelCodec
	return modelCodec
}

func canonicalTokenizerModel(model string) string {
	lowerModel := strings.ToLower(strings.TrimSpace(model))
	switch lowerModel {
	case "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna",
		"gpt-5.6-sol-openai-compact", "gpt-5.6-terra-openai-compact", "gpt-5.6-luna-openai-compact":
		return "gpt-5"
	default:
		return model
	}
}

func getTokenNum(tokenEncoder tokenizer.Codec, text string) int {
	tkm, _ := getTokenNumWithContext(nil, tokenEncoder, text)
	return tkm
}

func getTokenNumWithContext(ctx context.Context, tokenEncoder tokenizer.Codec, text string) (int, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	if text == "" {
		return 0, nil
	}
	if tokenEncoder == nil {
		tokenEncoder = ensureDefaultTokenEncoder()
	}

	total := 0
	for start := 0; start < len(text); {
		if tokenizerChunkHook != nil {
			tokenizerChunkHook()
		}
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}
		end := nextTokenizerChunkEnd(text, start)
		tkm, _ := tokenEncoder.Count(text[start:end])
		total += tkm
		start = end
	}
	return total, nil
}

func isPrintableNonSpaceASCII(b byte) bool {
	return b >= 0x21 && b <= 0x7E
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func nextTokenizerChunkEnd(text string, start int) int {
	remaining := len(text) - start
	if remaining <= tokenizerDenseChunkBytes {
		return len(text)
	}

	minEnd := start + tokenizerDenseChunkBytes
	maxEnd := start + tokenizerMaxChunkBytes
	if maxEnd > len(text) {
		maxEnd = len(text)
	}

	for i := maxEnd - 1; i >= minEnd; i-- {
		if text[i] == ' ' && isPrintableNonSpaceASCII(text[i-1]) {
			return i
		}
		if text[i] == '\n' && i+1 < maxEnd && isASCIIAlphaNum(text[i+1]) {
			return i + 1
		}
	}

	end := minEnd
	minBack := max(start+1, minEnd-(utf8.UTFMax-1))
	for end > minBack && !utf8.RuneStart(text[end]) {
		end--
	}
	if !utf8.RuneStart(text[end]) {
		end = minEnd
	}
	return end
}
