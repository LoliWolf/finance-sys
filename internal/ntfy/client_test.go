package ntfy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPublishSendsJSONAndReturnsMessageID(t *testing.T) {
	var received Message
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/", r.URL.Path)
		require.Empty(t, r.Header.Get("Authorization"))
		require.NoError(t, json.NewDecoder(r.Body).Decode(&received))
		_, _ = w.Write([]byte(`{"id":"abc123","time":1,"event":"message","topic":"notify"}`))
	}))
	defer server.Close()

	id, err := NewClient().Publish(context.Background(), server.URL+"/", time.Second, Message{Topic: "notify", Title: "多人共识", Message: "宏和科技", Priority: 3})
	require.NoError(t, err)
	require.Equal(t, "abc123", id)
	require.Equal(t, "多人共识", received.Title, "UTF-8 titles travel in the JSON body")
}

func TestPublishRejectsErrorsAndUnexpectedResponses(t *testing.T) {
	for name, reply := range map[string]func(http.ResponseWriter){
		"http error":  func(w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden) },
		"wrong topic": func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"id":"x","event":"message","topic":"other"}`)) },
		"not json":    func(w http.ResponseWriter) { _, _ = w.Write([]byte(`ok`)) },
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reply(w) }))
			defer server.Close()
			_, err := NewClient().Publish(context.Background(), server.URL, time.Second, Message{Topic: "notify", Message: "x"})
			require.Error(t, err)
		})
	}
}
