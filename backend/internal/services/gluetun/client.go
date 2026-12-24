package gluetun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/jfxdev/gardarr/internal/entities"
)

const (
	// Gluetun renamed the port forwarding endpoint: the generic one is tried
	// first and the OpenVPN-only one covers older releases.
	portForwardPath       = "/v1/portforward"
	legacyPortForwardPath = "/v1/openvpn/portforwarded"
	publicIPPath          = "/v1/publicip/ip"

	maxResponseBytes = 64 << 10
)

// controlClient reads from a Gluetun control server. It never follows
// redirects, so credentials only go to the configured address.
type controlClient struct {
	http *http.Client
}

func newControlClient(client *http.Client) *controlClient {
	copied := *client
	copied.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &controlClient{http: &copied}
}

// ForwardedPort returns the port the VPN provider forwarded. Gluetun answers
// 0 while it has none yet, which is reported as an error.
func (c *controlClient) ForwardedPort(ctx context.Context, config *entities.GluetunConfig) (int, error) {
	body, status, err := c.get(ctx, config, portForwardPath)
	if err == nil && status == http.StatusNotFound {
		body, status, err = c.get(ctx, config, legacyPortForwardPath)
	}
	if err != nil {
		return 0, err
	}
	if status != http.StatusOK {
		return 0, statusError("port forwarding", status)
	}
	var payload struct {
		Port int `json:"port"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return 0, errors.New("gluetun returned an unreadable port forwarding response")
	}
	if payload.Port <= 0 || payload.Port > 65535 {
		return 0, errors.New("gluetun has no forwarded port yet")
	}
	return payload.Port, nil
}

// PublicIP returns the address the VPN exposes to the internet.
func (c *controlClient) PublicIP(ctx context.Context, config *entities.GluetunConfig) (string, error) {
	body, status, err := c.get(ctx, config, publicIPPath)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", statusError("public IP", status)
	}
	var payload struct {
		PublicIP string `json:"public_ip"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", errors.New("gluetun returned an unreadable public IP response")
	}
	return payload.PublicIP, nil
}

func (c *controlClient) get(ctx context.Context, config *entities.GluetunConfig, path string) ([]byte, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(config.URL, "/")+path, nil)
	if err != nil {
		return nil, 0, errors.New("invalid gluetun control server address")
	}
	request.Header.Set("Accept", "application/json")
	if config.APIKey != "" {
		request.Header.Set("X-API-Key", config.APIKey)
	}
	if config.Username != "" || config.Password != "" {
		request.SetBasicAuth(config.Username, config.Password)
	}
	response, err := c.http.Do(request)
	if err != nil {
		// The transport error repeats the request URL; the address is the
		// operator's own, but credentials never travel in it.
		return nil, 0, fmt.Errorf("gluetun control server unreachable: %w", unwrapURLError(err))
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return nil, 0, fmt.Errorf("reading the gluetun response failed: %w", unwrapURLError(err))
	}
	return body, response.StatusCode, nil
}

func unwrapURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

func statusError(what string, status int) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("gluetun refused the %s request (HTTP %d): check the API key or credentials", what, status)
	default:
		return fmt.Errorf("gluetun %s request failed (HTTP %d)", what, status)
	}
}

// normalizeURL validates a control server address and trims a trailing slash.
func normalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("url must be an http or https address, such as http://gluetun:8000")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("url must not contain credentials, a query or a fragment")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}
