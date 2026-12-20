// Package wiredesk reads the pending-ACK queue of a subscription wire desk
// (the Xueqiu, Tonghuashun and East Money desks share one API contract)
// and ACKs posts once FinanceSys has stored them. Desks only
// keep original posts (no reposts or replies).
package wiredesk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"finance-sys/internal/config"
)

// maxAckBatch mirrors the desk's POST /api/acks limit.
const maxAckBatch = 500

// maxBlacklistBatch mirrors the desk's POST /api/blacklist limit.
const maxBlacklistBatch = 1000

// Author is the post's author on the source platform.
type Author struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Domain string `json:"domain,omitempty"`
}

// Image is one picture attached to a post.
type Image struct {
	URL string `json:"url"`
}

// Article is one stored post as returned by GET /api/articles.
type Article struct {
	ID           int64      `json:"id"`
	StatusID     int64      `json:"status_id"`
	Title        string     `json:"title"`
	DisplayTitle string     `json:"display_title"`
	Author       Author     `json:"author"`
	Text         string     `json:"text"`
	URL          string     `json:"url"`
	Images       []Image    `json:"images"`
	Symbols      []string   `json:"symbols"`
	Partial      bool       `json:"partial"`
	Origin       string     `json:"origin"`
	PublishedAt  *time.Time `json:"published_at"`
	SyncedAt     time.Time  `json:"synced_at"`
	Acked        bool       `json:"acked"`
}

// Page is one ascending page of pending posts.
type Page struct {
	Items       []Article `json:"items"`
	HasMore     bool      `json:"has_more"`
	NextAfterID int64     `json:"next_after_id"`
}

// AckResult is the desk's answer to a batch ACK.
type AckResult struct {
	Acked        []int64 `json:"acked"`
	AlreadyAcked []int64 `json:"already_acked"`
	Missing      []int64 `json:"missing"`
}

// Client talks to one wire desk.
type Client struct {
	name    string
	baseURL *url.URL
	token   string
	http    *http.Client
	// slowHTTP serves calls that make the desk read upstream first.
	slowHTTP *http.Client
}

// New builds a client from the FinanceSys source config; name labels errors
// (for example "xueqiu desk").
func New(name string, cfg config.WireDeskDocumentSourceConfig) (*Client, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "wire desk"
	}
	raw := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	base, err := url.Parse(raw)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, fmt.Errorf("%s base_url %q must be an absolute http(s) URL", name, cfg.BaseURL)
	}
	if cfg.RequestTimeoutMS <= 0 {
		return nil, fmt.Errorf("%s request_timeout_ms must be positive", name)
	}
	timeout := time.Duration(cfg.RequestTimeoutMS) * time.Millisecond
	return &Client{
		name:     name,
		baseURL:  base,
		token:    strings.TrimSpace(cfg.APIToken),
		http:     &http.Client{Timeout: timeout},
		slowHTTP: &http.Client{Timeout: max(timeout, subscribeTimeout)},
	}, nil
}

// Pending returns pending posts with id > afterID, oldest first.
func (c *Client) Pending(ctx context.Context, afterID int64, limit int) (Page, error) {
	query := url.Values{"state": {"pending"}, "order": {"asc"}, "limit": {strconv.Itoa(limit)}}
	if afterID > 0 {
		query.Set("after_id", strconv.FormatInt(afterID, 10))
	}
	var page Page
	if err := c.do(ctx, http.MethodGet, "/api/articles", query, nil, &page); err != nil {
		return Page{}, err
	}
	return page, nil
}

// Stats is the subscription and queue summary of a desk's /api/stats.
type Stats struct {
	Subscriptions int        `json:"subscriptions"`
	Enabled       int        `json:"enabled"`
	Articles      int        `json:"articles"`
	Pending       int        `json:"pending"`
	Acked         int        `json:"acked"`
	NextPollAt    *time.Time `json:"next_poll_at"`
	LastRunAt     *time.Time `json:"last_run_at"`
}

// Stats reads the desk summary; an error also means the desk is unreachable.
func (c *Client) Stats(ctx context.Context) (Stats, error) {
	var response struct {
		Stats *Stats `json:"stats"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/stats", nil, nil, &response); err != nil {
		return Stats{}, err
	}
	if response.Stats == nil {
		return Stats{}, fmt.Errorf("%s GET /api/stats: response has no stats", c.name)
	}
	return *response.Stats, nil
}

// Ack marks posts as consumed; ids are sent in batches the desk accepts.
func (c *Client) Ack(ctx context.Context, ids []int64, by string) (AckResult, error) {
	var total AckResult
	for start := 0; start < len(ids); start += maxAckBatch {
		end := start + maxAckBatch
		if end > len(ids) {
			end = len(ids)
		}
		var result AckResult
		body := map[string]any{"ids": ids[start:end], "by": by}
		if err := c.do(ctx, http.MethodPost, "/api/acks", nil, body, &result); err != nil {
			return total, err
		}
		total.Acked = append(total.Acked, result.Acked...)
		total.AlreadyAcked = append(total.AlreadyAcked, result.AlreadyAcked...)
		total.Missing = append(total.Missing, result.Missing...)
	}
	return total, nil
}

// Subscription is one subscribed account from GET /api/subscriptions.
type Subscription struct {
	ID             int64  `json:"id"`
	UserID         int64  `json:"user_id"`
	ScreenName     string `json:"screen_name"`
	Enabled        bool   `json:"enabled"`
	Blacklisted    bool   `json:"blacklisted"`
	FollowersCount int64  `json:"followers_count"`
	PendingCount   int    `json:"pending_count"`
	ArticleCount   int    `json:"article_count"`
	ProfileURL     string `json:"profile_url"`
	// BaselineDone is set once the desk stored the account's first posts.
	BaselineDone  bool       `json:"baseline_done"`
	CreatedAt     time.Time  `json:"created_at"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	LastError     string     `json:"last_error"`
	// Origin is OriginPool for subscriptions the blogger pool made, otherwise
	// "manual".
	Origin string `json:"origin"`
}

// OriginPool marks a subscription the blogger pool made.
const OriginPool = "pool"

// subscribeTimeout bounds a subscribe call, which waits for the desk to read
// the account upstream under the request spacing it shares with its polls; the
// general request timeout is often shorter than that queue.
const subscribeTimeout = 2 * time.Minute

// Subscriptions lists every subscription, enabled or not.
func (c *Client) Subscriptions(ctx context.Context) ([]Subscription, error) {
	var response struct {
		Items []Subscription `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/subscriptions", nil, nil, &response); err != nil {
		return nil, err
	}
	return response.Items, nil
}

// APIError is a non-2xx answer of a desk.
type APIError struct {
	Desk       string
	Method     string
	Path       string
	StatusCode int
	Body       []byte
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s %s %s: http %d: %s", e.Desk, e.Method, e.Path, e.StatusCode, snippet(e.Body))
}

// ErrBlacklisted means the desk refused an account on its blacklist.
var ErrBlacklisted = errors.New("account is on the desk blacklist")

// ErrAlreadySubscribed means the desk already has a subscription for the
// account.
var ErrAlreadySubscribed = errors.New("account is already subscribed on the desk")

// conflictError classifies a 409 of the subscription endpoints.
func conflictError(err error) error {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusConflict {
		return err
	}
	var body struct {
		Blacklisted  bool            `json:"blacklisted"`
		Subscription json.RawMessage `json:"subscription"`
	}
	if json.Unmarshal(apiErr.Body, &body) == nil {
		if body.Blacklisted {
			return fmt.Errorf("%w: %v", ErrBlacklisted, err)
		}
		if len(body.Subscription) > 0 && string(body.Subscription) != "null" {
			return fmt.Errorf("%w: %v", ErrAlreadySubscribed, err)
		}
	}
	return err
}

// Subscribe subscribes the account for the blogger pool, which the desk
// records as origin "pool". With ackBaseline the desk ACKs the posts of its
// first sync, so they never reach the ingestion runs.
func (c *Client) Subscribe(ctx context.Context, userID int64, ackBaseline bool) (Subscription, error) {
	var response struct {
		Subscription *Subscription `json:"subscription"`
	}
	body := map[string]any{"user_id": userID, "ack_baseline": ackBaseline, "origin": OriginPool}
	if err := c.doWith(ctx, c.slowHTTP, http.MethodPost, "/api/subscriptions", nil, body, &response); err != nil {
		return Subscription{}, conflictError(err)
	}
	if response.Subscription == nil {
		return Subscription{}, fmt.Errorf("%s POST /api/subscriptions: response has no subscription", c.name)
	}
	return *response.Subscription, nil
}

// SetSubscriptionEnabled pauses or resumes a subscription by its desk id.
func (c *Client) SetSubscriptionEnabled(ctx context.Context, subscriptionID int64, enabled bool) (Subscription, error) {
	var response struct {
		Subscription *Subscription `json:"subscription"`
	}
	path := "/api/subscriptions/" + strconv.FormatInt(subscriptionID, 10)
	if err := c.do(ctx, http.MethodPatch, path, nil, map[string]any{"enabled": enabled}, &response); err != nil {
		return Subscription{}, conflictError(err)
	}
	if response.Subscription == nil {
		return Subscription{}, fmt.Errorf("%s PATCH %s: response has no subscription", c.name, path)
	}
	return *response.Subscription, nil
}

// DeleteSubscription removes a subscription; purge also deletes its stored
// posts.
func (c *Client) DeleteSubscription(ctx context.Context, subscriptionID int64, purge bool) error {
	var response struct {
		Deleted bool `json:"deleted"`
	}
	path := "/api/subscriptions/" + strconv.FormatInt(subscriptionID, 10)
	if err := c.do(ctx, http.MethodDelete, path, url.Values{"purge": {strconv.FormatBool(purge)}}, nil, &response); err != nil {
		return err
	}
	if !response.Deleted {
		return fmt.Errorf("%s DELETE %s: desk did not confirm the deletion", c.name, path)
	}
	return nil
}

// AuthorArticles returns the author's stored posts, ACKed or not, newest
// first.
func (c *Client) AuthorArticles(ctx context.Context, authorID int64, limit int) ([]Article, error) {
	query := url.Values{"author_id": {strconv.FormatInt(authorID, 10)}, "state": {"all"}, "order": {"desc"}, "limit": {strconv.Itoa(limit)}}
	var page Page
	if err := c.do(ctx, http.MethodGet, "/api/articles", query, nil, &page); err != nil {
		return nil, err
	}
	return page.Items, nil
}

// DiscoveryRun is one bounded search of a desk for accounts worth
// subscribing (GET /api/discovery/runs/{id}).
type DiscoveryRun struct {
	ID            int64      `json:"id"`
	Status        string     `json:"status"`
	Channels      []string   `json:"channels"`
	MaxRequests   int        `json:"max_requests"`
	MaxCandidates int        `json:"max_candidates"`
	Requests      int        `json:"requests"`
	Candidates    int        `json:"candidates"`
	Error         string     `json:"error"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at"`
}

// Discovery run statuses; BLOCKED means the platform challenged the desk and
// the run stopped.
const (
	DiscoveryRunning   = "RUNNING"
	DiscoverySucceeded = "SUCCEEDED"
	DiscoveryFailed    = "FAILED"
	DiscoveryBlocked   = "BLOCKED"
)

// DiscoveryCandidate is an account a discovery run found. The desk leaves
// out blacklisted and subscribed accounts. FollowersCount is nil when the
// channel did not show it; admission reads it when it subscribes.
type DiscoveryCandidate struct {
	ID             int64     `json:"id"`
	RunID          int64     `json:"run_id"`
	UserID         int64     `json:"user_id"`
	ScreenName     string    `json:"screen_name"`
	FollowersCount *int64    `json:"followers_count"`
	Channels       []string  `json:"channels"`
	SignalScore    float64   `json:"signal_score"`
	SampleIDs      []int64   `json:"sample_ids"`
	FirstSeenAt    time.Time `json:"first_seen_at"`
	LastSeenAt     time.Time `json:"last_seen_at"`
}

// ErrDiscoveryUnsupported means the desk has no discovery endpoints.
var ErrDiscoveryUnsupported = errors.New("desk does not support discovery")

// StartDiscovery starts a discovery run; when one is already running the
// desk answers 409 and that run is returned instead.
func (c *Client) StartDiscovery(ctx context.Context, maxRequests int, maxCandidates int) (DiscoveryRun, error) {
	var response struct {
		Run *DiscoveryRun `json:"run"`
	}
	err := c.do(ctx, http.MethodPost, "/api/discovery/runs", nil, map[string]any{"max_requests": maxRequests, "max_candidates": maxCandidates}, &response)
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusNotFound:
			return DiscoveryRun{}, fmt.Errorf("%w: %v", ErrDiscoveryUnsupported, err)
		case http.StatusConflict:
			if json.Unmarshal(apiErr.Body, &response) == nil && response.Run != nil {
				return *response.Run, nil
			}
		}
	}
	if err != nil {
		return DiscoveryRun{}, err
	}
	if response.Run == nil {
		return DiscoveryRun{}, fmt.Errorf("%s POST /api/discovery/runs: response has no run", c.name)
	}
	return *response.Run, nil
}

// DiscoveryRunByID reads one discovery run.
func (c *Client) DiscoveryRunByID(ctx context.Context, id int64) (DiscoveryRun, error) {
	var response struct {
		Run *DiscoveryRun `json:"run"`
	}
	path := "/api/discovery/runs/" + strconv.FormatInt(id, 10)
	if err := c.do(ctx, http.MethodGet, path, nil, nil, &response); err != nil {
		return DiscoveryRun{}, err
	}
	if response.Run == nil {
		return DiscoveryRun{}, fmt.Errorf("%s GET %s: response has no run", c.name, path)
	}
	return *response.Run, nil
}

// DiscoveryCandidates lists a run's candidates, best signal first.
func (c *Client) DiscoveryCandidates(ctx context.Context, runID int64, limit int) ([]DiscoveryCandidate, error) {
	var response struct {
		Items []DiscoveryCandidate `json:"items"`
	}
	query := url.Values{"run_id": {strconv.FormatInt(runID, 10)}, "limit": {strconv.Itoa(limit)}}
	if err := c.do(ctx, http.MethodGet, "/api/discovery/candidates", query, nil, &response); err != nil {
		return nil, err
	}
	return response.Items, nil
}

// Poll priorities split a desk's polls 4:2:1 while it is behind schedule.
const (
	PollPriorityHigh   = "high"
	PollPriorityNormal = "normal"
	PollPriorityLow    = "low"
)

// PollPriority is one subscription's poll priority, by user id.
type PollPriority struct {
	UserID   int64  `json:"user_id"`
	Priority string `json:"priority"`
	Note     string `json:"note,omitempty"`
}

// PollPriorityResult is what the desk did with a SetPollPriorities call:
// priorities changed and unchanged, and user ids it has no subscription for.
type PollPriorityResult struct {
	Changed   int     `json:"changed"`
	Unchanged int     `json:"unchanged"`
	Missing   []int64 `json:"missing"`
}

// ErrPollPriorityUnsupported means the desk does not take poll priorities.
var ErrPollPriorityUnsupported = errors.New("desk does not support poll priorities")

// SetPollPriorities sends the listed subscriptions' poll priorities in one
// request; the desk keeps the other subscriptions' as they are.
func (c *Client) SetPollPriorities(ctx context.Context, items []PollPriority) (PollPriorityResult, error) {
	var response struct {
		Result *PollPriorityResult `json:"result"`
	}
	const path = "/api/subscriptions/poll-priorities"
	err := c.do(ctx, http.MethodPost, path, nil, map[string]any{"items": items}, &response)
	var apiErr *APIError
	if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusMethodNotAllowed) {
		return PollPriorityResult{}, fmt.Errorf("%w: %v", ErrPollPriorityUnsupported, err)
	}
	if err != nil {
		return PollPriorityResult{}, err
	}
	if response.Result == nil {
		return PollPriorityResult{}, fmt.Errorf("%s POST %s: response has no result", c.name, path)
	}
	return *response.Result, nil
}

// BlacklistEntry is an account the desk will never subscribe (again).
type BlacklistEntry struct {
	UserID     int64     `json:"user_id"`
	ScreenName string    `json:"screen_name"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

// Blacklist lists the desk's blacklist.
func (c *Client) Blacklist(ctx context.Context) ([]BlacklistEntry, error) {
	var response struct {
		Items []BlacklistEntry `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/blacklist", nil, nil, &response); err != nil {
		return nil, err
	}
	return response.Items, nil
}

// BlacklistItem asks the desk to blacklist one account.
type BlacklistItem struct {
	UserID     int64  `json:"user_id"`
	ScreenName string `json:"screen_name"`
	Reason     string `json:"reason"`
}

// BlacklistResult counts what the desk changed; listing an account also
// disables its subscription, and a repeat keeps the earliest entry.
type BlacklistResult struct {
	Added                 int `json:"added"`
	AlreadyListed         int `json:"already_listed"`
	DisabledSubscriptions int `json:"disabled_subscriptions"`
}

// AddToBlacklist lists the accounts in batches the desk accepts; each batch
// is one transaction on the desk.
func (c *Client) AddToBlacklist(ctx context.Context, items []BlacklistItem) (BlacklistResult, error) {
	var total BlacklistResult
	for start := 0; start < len(items); start += maxBlacklistBatch {
		end := min(start+maxBlacklistBatch, len(items))
		var response struct {
			Result *BlacklistResult `json:"result"`
		}
		if err := c.do(ctx, http.MethodPost, "/api/blacklist", nil, map[string]any{"items": items[start:end]}, &response); err != nil {
			return total, err
		}
		if response.Result == nil {
			return total, fmt.Errorf("%s POST /api/blacklist: response has no result", c.name)
		}
		total.Added += response.Result.Added
		total.AlreadyListed += response.Result.AlreadyListed
		total.DisabledSubscriptions += response.Result.DisabledSubscriptions
	}
	return total, nil
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	return c.doWith(ctx, c.http, method, path, query, body, out)
}

func (c *Client) doWith(ctx context.Context, client *http.Client, method, path string, query url.Values, body any, out any) error {
	target := *c.baseURL
	target.Path = strings.TrimRight(target.Path, "/") + path
	target.RawQuery = query.Encode()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("%s %s %s: encode body: %w", c.name, method, path, err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), reader)
	if err != nil {
		return fmt.Errorf("%s %s %s: %w", c.name, method, path, err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s %s: %w", c.name, method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("%s %s %s: read body: %w", c.name, method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &APIError{Desk: c.name, Method: method, Path: path, StatusCode: resp.StatusCode, Body: raw}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s %s %s: decode: %w", c.name, method, path, err)
	}
	return nil
}

func snippet(raw []byte) string {
	text := strings.ToValidUTF8(strings.TrimSpace(string(raw)), "?")
	runes := []rune(text)
	if len(runes) > 200 {
		return string(runes[:200]) + "..."
	}
	return text
}
