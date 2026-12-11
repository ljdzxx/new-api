package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tiktoken-go/tokenizer"
)

func TestCanonicalTokenizerModelGPT56(t *testing.T) {
	for _, model := range []string{
		"gpt-5.6-sol",
		"gpt-5.6-terra",
		"gpt-5.6-luna",
		"gpt-5.6-sol-openai-compact",
	} {
		if got := canonicalTokenizerModel(model); got != "gpt-5" {
			t.Fatalf("canonicalTokenizerModel(%q) = %q, want gpt-5", model, got)
		}
		if _, err := tokenizer.ForModel(tokenizer.Model(canonicalTokenizerModel(model))); err != nil {
			t.Fatalf("ForModel(gpt-5) failed for %q: %v", model, err)
		}
	}
}

func TestGPT56TokenizerIsNotCl100kFallback(t *testing.T) {
	InitTokenEncoders()
	got := getTokenEncoder("gpt-5.6-sol")
	want, err := tokenizer.ForModel(tokenizer.Model("gpt-5"))
	if err != nil {
		t.Fatalf("ForModel(gpt-5): %v", err)
	}
	text := "お誕生日おめでとう"
	gotCount, _ := got.Count(text)
	wantCount, _ := want.Count(text)
	if gotCount != wantCount {
		t.Fatalf("gpt-5.6-sol token count = %d, gpt-5 count = %d", gotCount, wantCount)
	}
}

func TestChunkedTokenizerPreservesExactCountOnNaturalTextAndCode(t *testing.T) {
	InitTokenEncoders()

	paragraph := strings.Join([]string{
		"The quick brown fox jumps over 13 lazy dogs! Don't forget we're testing contractions, numbers like 1234567, and multiple   spaces.",
		"func example(ctx context.Context, items []string) error {\n\tif len(items) == 0 {\n\t\treturn nil\n\t}\n\treturn nil\n}",
		"---/usr/local/bin/new-api\nNext line after punctuation.\n\nAnother paragraph with 中文字符、日本語かな、emoji 🚀✨, and JSON: {\"id\": 42, \"ok\": true}.",
	}, "\n")
	// ~35 KiB multi-chunk document spanning ~10 natural-boundary chunks.
	doc := strings.Repeat(paragraph+"\n", 90)
	require.Greater(t, len(doc), 8*tokenizerMaxChunkBytes)
	require.Less(t, len(doc), tokenizerFallbackThresholdBytes)

	for _, model := range []string{"gpt-4", "gpt-6.1-sol", "gpt-4o", "gpt-5.6-sol"} {
		enc := getTokenEncoder(model)
		want, err := enc.Count(doc)
		require.NoError(t, err)
		got := CountTextToken(doc, model)
		require.Equal(t, want, got, "chunked count drifted for model %s", model)
	}
}

func TestNextTokenizerChunkEndUTF8AndMalformedSafety(t *testing.T) {
	InitTokenEncoders()

	for _, unit := range []string{"é", "中", "�", "🚀"} {
		text := strings.Repeat(unit, 5000)
		for start := 0; start < len(text); {
			end := nextTokenizerChunkEnd(text, start)
			require.Greater(t, end, start)
			require.LessOrEqual(t, end, len(text))
			chunk := text[start:end]
			require.True(t, utf8.ValidString(chunk), "chunk split multi-byte UTF-8 rune %q at [%d:%d]", unit, start, end)
			start = end
		}
	}

	// Malformed UTF-8 consisting solely of continuation bytes (0x80) must still
	// advance strictly and terminate quickly without infinite loops.
	malformed := strings.Repeat("\x80", 12*1024)
	tokens := CountTextToken(malformed, "gpt-6.1-sol")
	require.Greater(t, tokens, 0)
}

func TestTokenizerNoQuadraticDegradationOnContinuousPieces(t *testing.T) {
	InitTokenEncoders()

	// Prior to chunking, a single 128 KiB continuous piece took ~18-22 seconds
	// per call in (*Codec).mergePairs + runtime.memmove. With 2 KiB dense
	// chunking, each 128 KiB case should complete in a fraction of a second.
	const targetBytes = 128 * 1024
	cases := []struct {
		name string
		text string
	}{
		{name: "spaces", text: strings.Repeat(" ", targetBytes)},
		{name: "ascii_letters", text: strings.Repeat("a", targetBytes)},
		{name: "symbols", text: strings.Repeat("=", targetBytes)},
		{name: "cjk", text: strings.Repeat("中", targetBytes/len("中"))},
		{name: "replacement_char", text: strings.Repeat("�", targetBytes/len("�"))},
	}

	for _, model := range []string{"gpt-6.1-sol", "gpt-5.6-sol"} {
		for _, tc := range cases {
			t.Run(model+"/"+tc.name, func(t *testing.T) {
				start := time.Now()
				tokens := CountTextToken(tc.text, model)
				elapsed := time.Since(start)
				require.Greater(t, tokens, 0)
				require.Less(t, elapsed, 3*time.Second, "unexpected slow tokenization (%v) for %s/%s", elapsed, model, tc.name)
			})
		}
	}
}

func TestCountTextTokenOversizedPayloadLinearFallback(t *testing.T) {
	InitTokenEncoders()

	// Multi-megabyte continuous payloads (matching the 5-6 MiB production
	// incident profile) exceed tokenizerFallbackThresholdBytes and use O(N)
	// estimation with a minimum token floor for uninterrupted single-word runs.
	const size = 2 * 1024 * 1024
	for _, tc := range []struct {
		name string
		text string
	}{
		{name: "continuous_symbols", text: strings.Repeat("=", size)},
		{name: "continuous_letters", text: strings.Repeat("a", size)},
		{name: "continuous_spaces", text: strings.Repeat(" ", size)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			tokens, err := CountTextTokenWithContext(context.Background(), tc.text, "gpt-6.1-sol")
			elapsed := time.Since(start)
			require.NoError(t, err)
			require.GreaterOrEqual(t, tokens, size/tokenizerFallbackMinBytesPerToken)
			require.Less(t, elapsed, time.Second, "oversized fallback took too long: %v", elapsed)
		})
	}
}

func TestCountTextTokenAndEstimateRequestTokenContextCancellation(t *testing.T) {
	InitTokenEncoders()
	gin.SetMode(gin.TestMode)

	// 1. Pre-canceled context returns immediately across OpenAI, oversized OpenAI, and non-OpenAI paths.
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()

	for _, tc := range []struct {
		name  string
		model string
		text  string
	}{
		{name: "openai_chunked", model: "gpt-5.6-sol", text: strings.Repeat("=", 32*1024)},
		{name: "openai_oversized", model: "gpt-6.1-sol", text: strings.Repeat("a", tokenizerFallbackThresholdBytes+4096)},
		{name: "non_openai_estimator", model: "claude-3-5-sonnet", text: strings.Repeat("hello ", 20000)},
	} {
		t.Run("precanceled/"+tc.name, func(t *testing.T) {
			tokens, err := CountTextTokenWithContext(canceledCtx, tc.text, tc.model)
			require.ErrorIs(t, err, context.Canceled)
			require.Zero(t, tokens)
		})
	}

	// 2. Deterministic mid-tokenization cancellation stops at the current chunk boundary.
	t.Run("mid_chunk_cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		chunksSeen := 0
		prevHook := tokenizerChunkHook
		tokenizerChunkHook = func() {
			chunksSeen++
			if chunksSeen == 3 {
				cancel()
			}
		}
		t.Cleanup(func() {
			tokenizerChunkHook = prevHook
		})

		// 64 KiB dense input would require 32 chunks if not canceled.
		tokens, err := CountTextTokenWithContext(ctx, strings.Repeat("=", 64*1024), "gpt-6.1-sol")
		require.ErrorIs(t, err, context.Canceled)
		require.Zero(t, tokens)
		require.Equal(t, 3, chunksSeen, "tokenizer should stop immediately on the chunk where ctx is canceled")
	})

	// 3. EstimateRequestToken propagates downstream request cancellation for both OpenAI and Gemini models.
	t.Run("estimate_request_token_propagates_cancel", func(t *testing.T) {
		oldCount := constant.CountToken
		constant.CountToken = true
		t.Cleanup(func() { constant.CountToken = oldCount })

		for _, model := range []string{"gpt-6.1-sol", "gemini-2.5-flash"} {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil).WithContext(canceledCtx)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, model)

			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIResponses}
			meta := &types.TokenCountMeta{CombineText: strings.Repeat("=", 64*1024)}
			tokens, err := EstimateRequestToken(c, meta, info)
			require.True(t, errors.Is(err, context.Canceled), "expected context.Canceled for %s, got %v", model, err)
			require.Zero(t, tokens)
		}
	})
}
