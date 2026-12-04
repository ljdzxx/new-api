package model

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/require"
)

func TestDeepSeekChannelMessagesPathSettings(t *testing.T) {
	ch := Channel{Type: constant.ChannelTypeDeepSeek}
	require.NoError(t, ch.ValidateSettings())
	for _, path := range []string{"/v1/messages", ""} {
		ch.SetOtherSettings(dto.ChannelOtherSettings{DeepSeekMessagesPath: path})
		require.NoError(t, ch.ValidateSettings())
		require.Equal(t, path, ch.GetOtherSettings().DeepSeekMessagesPath)
	}
	for _, path := range []string{"messages", "https://example.com/v1/messages", "//example.com", "/v1/messages?q=1", "/v1/messages#fragment", "/%zz"} {
		ch.SetOtherSettings(dto.ChannelOtherSettings{DeepSeekMessagesPath: path})
		require.Error(t, ch.ValidateSettings(), path)
	}
}
