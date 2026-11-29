// Package ntfy publishes messages to a self-hosted ntfy server through its
// JSON publishing API, which keeps UTF-8 titles out of HTTP headers.
package ntfy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Action struct {
	Action string `json:"action"`
	Label  string `json:"label"`
	URL    string `json:"url"`
}

type Message struct {
	Topic    string   `json:"topic"`
	Title    string   `json:"title,omitempty"`
	Message  string   `json:"message"`
	Tags     []string `json:"tags,omitempty"`
	Priority int      `json:"priority,omitempty"`
	Click    string   `json:"click,omitempty"`
	Actions  []Action `json:"actions,omitempty"`
}

type Client struct {
	http *http.Client
}

// NewClient connects directly: the server is on the LAN, and an inherited
// HTTP(S)_PROXY would route the request through a proxy that cannot reach it.
func NewClient() *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Client{http: &http.Client{Transport: transport}}
}

type publishResponse struct {
	ID    string `json:"id"`
	Event string `json:"event"`
	Topic string `json:"topic"`
}

// Publish returns the server-assigned message ID. Accepted by the server does
// not mean a phone displayed it.
func (c *Client) Publish(ctx context.Context, baseURL string, timeout time.Duration, message Message) (string, error) {
	body, err := json.Marshal(message)
	if err != nil {
		return "", fmt.Errorf("encode ntfy message: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("build ntfy request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	response, err := c.http.Do(request)
	if err != nil {
		return "", fmt.Errorf("publish to ntfy: %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return "", fmt.Errorf("read ntfy response: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ntfy rejected the message: HTTP %d %s", response.StatusCode, strings.TrimSpace(string(raw)))
	}
	var decoded publishResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return "", fmt.Errorf("decode ntfy response: %w", err)
	}
	if decoded.Event != "message" || decoded.Topic != message.Topic || decoded.ID == "" {
		return "", fmt.Errorf("unexpected ntfy response event=%q topic=%q", decoded.Event, decoded.Topic)
	}
	return decoded.ID, nil
}
