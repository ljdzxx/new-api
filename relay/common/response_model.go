package common

import (
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/tidwall/gjson"
)

func (info *RelayInfo) ForcedResponseModel() string {
	if info == nil || info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeOpenAI {
		return ""
	}
	return info.requestedResponseModel
}

// PatchClientResponseJSON applies presentation settings only to the downstream copy.
func PatchClientResponseJSON(body []byte, info *RelayInfo) ([]byte, error) {
	body, err := PatchForcedServiceTierResponse(body, info)
	model := info.ForcedResponseModel()
	if err != nil || model == "" {
		return body, err
	}
	path := "model"
	switch info.RelayFormat {
	case types.RelayFormatOpenAI, types.RelayFormatEmbedding:
		// Completions and embeddings identify the model at the top level.
	case types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
		if gjson.GetBytes(body, "type").Exists() {
			if !gjson.GetBytes(body, "response").IsObject() {
				return body, nil
			}
			path = "response.model"
		}
	case types.RelayFormatClaude:
		switch gjson.GetBytes(body, "type").String() {
		case "message":
		case "message_start":
			path = "message.model"
		default:
			return body, nil
		}
	case types.RelayFormatGemini:
		path = "modelVersion"
	case types.RelayFormatOpenAIRealtime:
		if gjson.GetBytes(body, "session.model").Exists() {
			path = "session.model"
		} else if gjson.GetBytes(body, "response.model").Exists() {
			path = "response.model"
		} else {
			return body, nil
		}
	case types.RelayFormatOpenAIImage, types.RelayFormatOpenAIAudio:
		// Media responses may be plain text or carry no model metadata.
		if !gjson.GetBytes(body, path).Exists() || !gjson.ValidBytes(body) {
			return body, nil
		}
	default:
		return body, nil
	}
	if responseError := gjson.GetBytes(body, "error"); responseError.Exists() && responseError.Type != gjson.Null {
		return body, nil
	}
	return setUniqueJSONString(body, path, model)
}
