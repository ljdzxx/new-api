package openai

import (
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/gin-gonic/gin"
)

func sendClientStreamData(c *gin.Context, info *relaycommon.RelayInfo, data string) error {
	if info == nil || (info.ForcedServiceTier == "" && info.ForcedResponseModel() == "") {
		return helper.StringData(c, data)
	}
	body, err := relaycommon.PatchClientResponseJSON(common.StringToByteSlice(data), info)
	if err != nil {
		return err
	}
	return helper.StringData(c, string(body))
}

func sendClientStreamObject(c *gin.Context, info *relaycommon.RelayInfo, object any) error {
	body, err := common.Marshal(object)
	if err != nil {
		return err
	}
	return sendClientStreamData(c, info, string(body))
}
