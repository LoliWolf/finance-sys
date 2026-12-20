package llm

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChatStreamAssemblesOnlyFinalContent(t *testing.T) {
	source := ": heartbeat\n\ndata: {\"choices\":[{\"delta\":{\"reasoning_content\":\"private reasoning\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\n" +
		"data: {\"choices\":[],\"usage\":{}}\n\ndata: [DONE]\n\n"
	raw, err := readChatStream(strings.NewReader(source))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private reasoning")
	var result chatCompletionResponse
	require.NoError(t, json.Unmarshal(raw, &result))
	require.Equal(t, "hello", result.Choices[0].Message.Content)
}

func TestChatStreamRejectsTruncationAndErrorEvents(t *testing.T) {
	for _, source := range []string{
		"data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n",
		"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n",
		"data: {\"error\":{\"message\":\"secret\"}}\n\n",
	} {
		result, err := readChatStream(strings.NewReader(source))
		require.Error(t, err)
		require.Nil(t, result)
		require.NotContains(t, err.Error(), "secret")
	}
}

func TestChatStreamMarksOnlyRelayAndConnectionFailuresRetryable(t *testing.T) {
	for _, tc := range []struct {
		source    string
		retryable bool
	}{
		{"data: {\"error\":{\"message\":\"upstream overloaded\"}}\n\n", true},
		{"data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n", true},
		{"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n", false},
		{"data: not-json\n\n", false},
	} {
		_, err := readChatStream(strings.NewReader(tc.source))
		var protocolError *streamError
		require.ErrorAs(t, err, &protocolError)
		require.Equal(t, tc.retryable, protocolError.retryable, tc.source)
	}
}
