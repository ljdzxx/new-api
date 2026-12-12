package operation_setting

import "strings"

const (
	// Web search
	WebSearchPriceHigh = 25.00
	WebSearchPrice     = 10.00
	// File search
	FileSearchPrice                       = 2.5
	GeminiGoogleSearchQueryPrice          = 14.0
	GeminiGoogleSearchGroundedPromptPrice = 35.0
)

const (
	GPTImage1Low1024x1024    = 0.011
	GPTImage1Low1024x1536    = 0.016
	GPTImage1Low1536x1024    = 0.016
	GPTImage1Medium1024x1024 = 0.042
	GPTImage1Medium1024x1536 = 0.063
	GPTImage1Medium1536x1024 = 0.063
	GPTImage1High1024x1024   = 0.167
	GPTImage1High1024x1536   = 0.25
	GPTImage1High1536x1024   = 0.25
)

const (
	// Gemini Audio Input Price
	Gemini25FlashPreviewInputAudioPrice     = 1.00
	Gemini25FlashProductionInputAudioPrice  = 1.00 // for `gemini-2.5-flash`
	Gemini25FlashLitePreviewInputAudioPrice = 0.50
	Gemini25FlashNativeAudioInputAudioPrice = 3.00
	Gemini20FlashInputAudioPrice            = 0.70
	GeminiRoboticsER15InputAudioPrice       = 1.00
)

const (
	// Claude Web search
	ClaudeWebSearchPrice = 10.00
)

func GetClaudeWebSearchPricePerThousand() float64 {
	return ClaudeWebSearchPrice
}

// GetGeminiGoogleSearchBilling 按实际上游模型选择唯一收费单位及美元千次价格。
func GetGeminiGoogleSearchBilling(modelName string) (string, float64) {
	modelName = strings.ToLower(strings.TrimPrefix(modelName, "models/"))
	if strings.HasPrefix(modelName, "gemini-2.5") || strings.HasPrefix(modelName, "gemini-2.0") || strings.HasPrefix(modelName, "gemini-1.5") {
		return "google_search_grounded_prompt", GeminiGoogleSearchGroundedPromptPrice
	}
	return "google_search", GeminiGoogleSearchQueryPrice
}

// IsWebSearchPremium 判断是否命中旧版 $25/千次 的预览版网页搜索高价档位。
// 标准 web_search（含 web_search_2* 日期版本）以及非 gpt-4o/gpt-4.1 系列模型
// （如 gpt-5*、o3*、o4*、codex-* 等）均按 $10/千次 标准档计费；
// 仅 gpt-4o* 与 gpt-4.1* 使用 web_search_preview（或 *-search-preview 模型）时按 $25/千次 计费。
func IsWebSearchPremium(toolName string, modelName string) bool {
	tool := strings.ToLower(strings.TrimSpace(toolName))
	if tool == "web_search" || strings.HasPrefix(tool, "web_search_2") {
		return false
	}
	model := strings.ToLower(strings.TrimSpace(modelName))
	return strings.HasPrefix(model, "gpt-4o") || strings.HasPrefix(model, "gpt-4.1")
}

func GetWebSearchPriceForToolPerThousand(toolName string, modelName string, contextSize string) float64 {
	if IsWebSearchPremium(toolName, modelName) {
		return WebSearchPriceHigh
	}
	return WebSearchPrice
}

func GetWebSearchPricePerThousand(modelName string, contextSize string) float64 {
	return GetWebSearchPriceForToolPerThousand("", modelName, contextSize)
}

func GetFileSearchPricePerThousand() float64 {
	return FileSearchPrice
}

func GetGeminiInputAudioPricePerMillionTokens(modelName string) float64 {
	if strings.HasPrefix(modelName, "gemini-2.5-flash-preview-native-audio") {
		return Gemini25FlashNativeAudioInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-2.5-flash-preview-lite") {
		return Gemini25FlashLitePreviewInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-2.5-flash-preview") {
		return Gemini25FlashPreviewInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-2.5-flash") {
		return Gemini25FlashProductionInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-2.0-flash") {
		return Gemini20FlashInputAudioPrice
	} else if strings.HasPrefix(modelName, "gemini-robotics-er-1.5") {
		return GeminiRoboticsER15InputAudioPrice
	}
	return 0
}

func GetGPTImage1PriceOnceCall(quality string, size string) float64 {
	prices := map[string]map[string]float64{
		"low": {
			"1024x1024": GPTImage1Low1024x1024,
			"1024x1536": GPTImage1Low1024x1536,
			"1536x1024": GPTImage1Low1536x1024,
		},
		"medium": {
			"1024x1024": GPTImage1Medium1024x1024,
			"1024x1536": GPTImage1Medium1024x1536,
			"1536x1024": GPTImage1Medium1536x1024,
		},
		"high": {
			"1024x1024": GPTImage1High1024x1024,
			"1024x1536": GPTImage1High1024x1536,
			"1536x1024": GPTImage1High1536x1024,
		},
	}

	if qualityMap, exists := prices[quality]; exists {
		if price, exists := qualityMap[size]; exists {
			return price
		}
	}

	return GPTImage1High1024x1024
}
