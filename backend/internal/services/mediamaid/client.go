package mediamaid

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	maxResponseBytes = 1 << 20
	requestTimeout   = 60 * time.Second
	userAgent        = "Gardarr-MediaMaid/1.0"
)

// organizeRequest is the body of POST /api/v1/organize. Media Maid rejects
// "automatic" combined with a manual identification, so exactly one of the two
// is ever set.
type organizeRequest struct {
	Path      string `json:"path"`
	Automatic bool   `json:"automatic,omitempty"`
	Kind      string `json:"kind,omitempty"`
	TMDBID    int    `json:"tmdb_id,omitempty"`
	Title     string `json:"title,omitempty"`
	Year      int    `json:"year,omitempty"`
}

// OrganizeResult is the outcome Media Maid reports for one source file.
type OrganizeResult struct {
	Source string `json:"source,omitempty"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
}

type organizeResponse struct {
	Results []OrganizeResult `json:"results"`
}

// client talks to one Media Maid instance. It never follows redirects, so the
// bearer token cannot be replayed to another host.
type client struct {
	baseURL string
	token   string
	http    *http.Client
}

func newClient(baseURL, token string) *client {
	return &client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http: &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *client) do(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, 0, errors.New("invalid Media Maid URL")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, transportError(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, 0, transportError(err)
	}
	return data, resp.StatusCode, nil
}

// transportError drops the *url.Error wrapper, whose message embeds the
// request URL, and keeps only the class of failure. errors.Is still matches
// context.Canceled and context.DeadlineExceeded.
func transportError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("Media Maid request canceled: %w", context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("Media Maid did not answer in time: %w", context.DeadlineExceeded)
	default:
		return errors.New("Media Maid is unreachable")
	}
}

// Organize asks Media Maid to organize one file or folder.
func (c *client) Organize(ctx context.Context, req organizeRequest) ([]OrganizeResult, error) {
	data, status, err := c.do(ctx, http.MethodPost, "/api/v1/organize", req)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, statusError(status, data)
	}
	var parsed organizeResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, errors.New("Media Maid returned an unreadable response")
	}
	return parsed.Results, nil
}

// Info calls GET /api/v1/info, which needs a valid token and changes nothing.
func (c *client) Info(ctx context.Context) error {
	data, status, err := c.do(ctx, http.MethodGet, "/api/v1/info", nil)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return statusError(status, data)
	}
	return nil
}

func statusError(status int, body []byte) error {
	var payload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &payload) == nil && payload.Error != "" && len(payload.Error) <= 100 {
		return fmt.Errorf("Media Maid returned status %d: %s", status, payload.Error)
	}
	return fmt.Errorf("Media Maid returned status %d", status)
}
