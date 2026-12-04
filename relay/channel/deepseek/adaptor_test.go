package deepseek

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestMessagesPathOverride(t *testing.T) {
	const base = "https://gateway.example/proxy"
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatClaude,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: base + "/"},
	}
	a := Adaptor{}
	checkURL := func(want string) {
		t.Helper()
		got, err := a.GetRequestURL(info)
		require.NoError(t, err)
		require.Equal(t, base+want, got)
	}
	checkURL("/anthropic/v1/messages")
	info.ChannelOtherSettings = dto.ChannelOtherSettings{DeepSeekMessagesPath: "/v1/messages"}
	checkURL("/v1/messages")
	info.IsStream = true
	checkURL("/v1/messages")

	info.ChannelBaseUrl = base
	info.RelayFormat = types.RelayFormatOpenAI
	info.RelayMode = relayconstant.RelayModeChatCompletions
	checkURL("/v1/chat/completions")
	info.RelayMode = relayconstant.RelayModeCompletions
	checkURL("/beta/completions")
}
