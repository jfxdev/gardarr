// Package greader is a reader.Reader for the Google Reader API, which many
// self-hosted and hosted RSS readers implement (for example FreshRSS and
// Miniflux). BaseURL is the API root, the URL under which
// "accounts/ClientLogin" and "reader/api/0" live.
package greader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jfxdev/gardarr/internal/services/rsssource/reader"
)

const (
	maxResponseSize = 10 << 20
	maxTokenSize    = 4 << 10
	longItemPrefix  = "tag:google.com,2005:reader/item/"
	// DefaultTrigger is the label items are marked with to be downloaded.
	DefaultTrigger = "user/-/label/gardarr"
	// StarredTrigger selects the reader's starred items.
	StarredTrigger = "user/-/state/com.google/starred"
	// labelPrefix starts the stream ID of a label.
	labelPrefix = "user/-/label/"
	// ProfileSeparator separates a label from the quality profile it asks
	// for: items labelled "gardarr:2160p hevc" are downloaded in 2160p HEVC.
	ProfileSeparator   = ":"
	maxTriggerVariants = 20
)

var errUnauthorized = errors.New("the RSS reader rejected the credentials")

type Client struct {
	baseURL  string
	username string
	secret   string
	http     *http.Client

	mu   sync.Mutex
	auth string
	// token is the action token ("T") of auth. Some readers, for example
	// Miniflux, authenticate POST requests by it rather than by the header.
	token string
}

// New builds a client. httpClient may be nil.
func New(cfg reader.Config, httpClient *http.Client) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("the RSS reader URL must be an absolute http(s) URL")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	return &Client{baseURL: base, username: cfg.Username, secret: cfg.Secret, http: httpClient}, nil
}

func (c *Client) Test(ctx context.Context) error {
	c.mu.Lock()
	c.auth, c.token = "", ""
	c.mu.Unlock()
	_, err := c.ListFeeds(ctx)
	return err
}

type subscriptionList struct {
	Subscriptions []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		URL   string `json:"url"`
	} `json:"subscriptions"`
}

func (c *Client) ListFeeds(ctx context.Context) ([]reader.Feed, error) {
	var body subscriptionList
	if err := c.do(ctx, http.MethodGet, "reader/api/0/subscription/list", url.Values{"output": {"json"}}, nil, &body); err != nil {
		return nil, err
	}
	feeds := make([]reader.Feed, 0, len(body.Subscriptions))
	for _, sub := range body.Subscriptions {
		feeds = append(feeds, reader.Feed{ID: sub.ID, Title: sub.Title, URL: sub.URL})
	}
	return feeds, nil
}

type streamItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Published int64  `json:"published"`
	Canonical []struct {
		Href string `json:"href"`
	} `json:"canonical"`
	Alternate []struct {
		Href string `json:"href"`
	} `json:"alternate"`
	Summary struct {
		Content string `json:"content"`
	} `json:"summary"`
	Content struct {
		Content string `json:"content"`
	} `json:"content"`
	Origin struct {
		StreamID string `json:"streamId"`
		Title    string `json:"title"`
	} `json:"origin"`
}

type streamContents struct {
	Items []streamItem `json:"items"`
}

func (c *Client) ListTriggered(ctx context.Context, trigger string, n int) ([]reader.Item, error) {
	trigger = strings.TrimSpace(trigger)
	if trigger == "" {
		trigger = DefaultTrigger
	}
	if n <= 0 {
		n = 100
	}
	var body streamContents
	query := url.Values{"output": {"json"}, "n": {strconv.Itoa(n)}}
	if err := c.do(ctx, http.MethodGet, "reader/api/0/stream/contents/"+escapeStreamID(trigger), query, nil, &body); err != nil {
		return nil, err
	}
	return convertItems(body.Items), nil
}

type tagList struct {
	Tags []struct {
		ID string `json:"id"`
	} `json:"tags"`
}

// ListTriggerVariants returns the trigger and, when it is a label, every
// label "<label>:<profile>" of the account, so the user picks a quality
// while marking the item.
func (c *Client) ListTriggerVariants(ctx context.Context, trigger string) ([]reader.TriggerVariant, error) {
	trigger = strings.TrimSpace(trigger)
	if trigger == "" {
		trigger = DefaultTrigger
	}
	variants := []reader.TriggerVariant{{Stream: trigger}}
	if !strings.HasPrefix(trigger, labelPrefix) {
		return variants, nil
	}
	var body tagList
	if err := c.do(ctx, http.MethodGet, "reader/api/0/tag/list", url.Values{"output": {"json"}}, nil, &body); err != nil {
		return variants, err
	}
	prefix := trigger + ProfileSeparator
	for _, tag := range body.Tags {
		profile, found := strings.CutPrefix(tag.ID, prefix)
		profile = strings.TrimSpace(profile)
		if !found || profile == "" {
			continue
		}
		if len(variants) > maxTriggerVariants {
			break
		}
		variants = append(variants, reader.TriggerVariant{Stream: tag.ID, Profile: profile})
	}
	return variants, nil
}

func (c *Client) GetItem(ctx context.Context, itemID string) (*reader.Item, error) {
	id, err := NormalizeItemID(itemID)
	if err != nil {
		return nil, err
	}
	var body streamContents
	form := url.Values{"i": {id}}
	if err := c.do(ctx, http.MethodPost, "reader/api/0/stream/items/contents", url.Values{"output": {"json"}}, form, &body); err != nil {
		return nil, err
	}
	items := convertItems(body.Items)
	for i := range items {
		if items[i].ID == id {
			return &items[i], nil
		}
	}
	return nil, reader.ErrItemNotFound
}

// NormalizeItemID returns the long form of a Google Reader item ID. Readers
// accept the decimal short form and the long hexadecimal form; storing one
// form keeps deduplication exact.
func NormalizeItemID(itemID string) (string, error) {
	id := strings.TrimSpace(itemID)
	if id == "" {
		return "", fmt.Errorf("%w: item ID is required", reader.ErrInvalidItemID)
	}
	if strings.HasPrefix(id, longItemPrefix) {
		hex := strings.ToLower(strings.TrimPrefix(id, longItemPrefix))
		value, err := strconv.ParseUint(hex, 16, 64)
		if err != nil {
			return "", fmt.Errorf("%w %q", reader.ErrInvalidItemID, itemID)
		}
		return fmt.Sprintf("%s%016x", longItemPrefix, value), nil
	}
	value, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return "", fmt.Errorf("%w %q", reader.ErrInvalidItemID, itemID)
	}
	return fmt.Sprintf("%s%016x", longItemPrefix, value), nil
}

func convertItems(items []streamItem) []reader.Item {
	out := make([]reader.Item, 0, len(items))
	for _, item := range items {
		id, err := NormalizeItemID(item.ID)
		if err != nil {
			continue
		}
		link := ""
		if len(item.Canonical) > 0 {
			link = item.Canonical[0].Href
		} else if len(item.Alternate) > 0 {
			link = item.Alternate[0].Href
		}
		content := item.Content.Content
		if item.Summary.Content != "" && item.Summary.Content != content {
			content = strings.TrimSpace(content + "\n" + item.Summary.Content)
		}
		out = append(out, reader.Item{
			ID: id, FeedID: item.Origin.StreamID, FeedTitle: item.Origin.Title, Title: item.Title,
			Link: link, Content: content, Published: time.Unix(item.Published, 0).UTC(),
		})
	}
	return out
}

// escapeStreamID escapes each path segment of a stream ID, keeping the
// slashes the API expects (labels may contain spaces).
func escapeStreamID(streamID string) string {
	parts := strings.Split(streamID, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func (c *Client) login(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.auth != "" {
		return c.auth, nil
	}
	form := url.Values{"Email": {c.username}, "Passwd": {c.secret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/accounts/ClientLogin", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("RSS reader login failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", errUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("RSS reader login failed with status %d", resp.StatusCode)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "Auth="); ok && value != "" {
			c.auth = value
			return value, nil
		}
	}
	return "", errors.New("RSS reader login returned no Auth token")
}

func (c *Client) invalidate(auth string) {
	c.mu.Lock()
	if c.auth == auth {
		c.auth, c.token = "", ""
	}
	c.mu.Unlock()
}

// actionToken returns the action token of auth, read once from
// reader/api/0/token. A reader without that endpoint gets no token: POST
// requests then rely on the Authorization header alone.
func (c *Client) actionToken(ctx context.Context, auth string) (string, error) {
	c.mu.Lock()
	if c.auth == auth && c.token != "" {
		token := c.token
		c.mu.Unlock()
		return token, nil
	}
	c.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/reader/api/0/token", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "GoogleLogin auth="+auth)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("RSS reader request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return "", errUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return "", nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenSize))
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	c.mu.Lock()
	if c.auth == auth {
		c.token = token
	}
	c.mu.Unlock()
	return token, nil
}

// do calls an API path and decodes JSON into out, logging in again once when
// the stored token expired. A POST also carries the action token, as the
// field "T". Every failure is marked reader.ErrUnavailable, except
// reader.ErrItemNotFound.
func (c *Client) do(ctx context.Context, method, path string, query, form url.Values, out interface{}) error {
	for attempt := 0; attempt < 2; attempt++ {
		status, err := c.attempt(ctx, method, path, query, form, out)
		if status == http.StatusUnauthorized && attempt == 0 {
			continue
		}
		return unavailable(err)
	}
	return unavailable(errUnauthorized)
}

func (c *Client) attempt(ctx context.Context, method, path string, query, form url.Values, out interface{}) (int, error) {
	auth, err := c.login(ctx)
	if err != nil {
		return 0, err
	}
	if method == http.MethodPost {
		token, err := c.actionToken(ctx, auth)
		if errors.Is(err, errUnauthorized) {
			c.invalidate(auth)
			return http.StatusUnauthorized, err
		}
		if err != nil {
			return 0, err
		}
		if token != "" {
			withToken := url.Values{"T": {token}}
			for key, values := range form {
				withToken[key] = values
			}
			form = withToken
		}
	}
	status, err := c.request(ctx, method, path, query, form, auth, out)
	if status == http.StatusUnauthorized {
		c.invalidate(auth)
	}
	return status, err
}

// unavailableError marks a reader failure without changing its message.
type unavailableError struct{ err error }

func (e unavailableError) Error() string        { return e.err.Error() }
func (e unavailableError) Unwrap() error        { return e.err }
func (e unavailableError) Is(target error) bool { return target == reader.ErrUnavailable }

func unavailable(err error) error {
	if err == nil || errors.Is(err, reader.ErrItemNotFound) {
		return err
	}
	return unavailableError{err: err}
}

func (c *Client) request(ctx context.Context, method, path string, query, form url.Values, auth string, out interface{}) (int, error) {
	endpoint := c.baseURL + "/" + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "GoogleLogin auth="+auth)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("RSS reader request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return resp.StatusCode, errUnauthorized
	}
	if resp.StatusCode == http.StatusNotFound {
		return resp.StatusCode, reader.ErrItemNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, fmt.Errorf("RSS reader returned status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseSize)).Decode(out); err != nil {
		return resp.StatusCode, fmt.Errorf("invalid RSS reader response: %w", err)
	}
	return resp.StatusCode, nil
}
