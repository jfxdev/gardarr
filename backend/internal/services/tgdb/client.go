package tgdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/jfxdev/gardarr/pkg/env"
)

const (
	// searchBaseURL serves ByGameName; v1.1 handles search modes correctly
	searchBaseURL = "https://api.thegamesdb.net/v1.1"
	// lookupBaseURL serves ByGameID, which exists only in v1
	lookupBaseURL = "https://api.thegamesdb.net/v1"
)

// ErrNotFound is returned when TGDB has no game with the requested ID
var ErrNotFound = errors.New("tgdb game not found")

// GameResult represents a single game returned by the API
type GameResult struct {
	ID          int    `json:"id"`
	GameTitle   string `json:"game_title"`
	ReleaseDate string `json:"release_date"`
	Platform    int    `json:"platform"`
	Overview    string `json:"overview"`
}

// BoxartImage represents an image associated with a game
type BoxartImage struct {
	ID         int    `json:"id"`
	Type       string `json:"type"`
	Side       string `json:"side"`
	Filename   string `json:"filename"`
	Resolution string `json:"resolution"`
}

// BoxartData holds the base URLs and the image data mapped by game ID
type BoxartData struct {
	BaseURL struct {
		Original           string `json:"original"`
		Small              string `json:"small"`
		Thumb              string `json:"thumb"`
		CroppedCenterThumb string `json:"cropped_center_thumb"`
		Medium             string `json:"medium"`
		Large              string `json:"large"`
	} `json:"base_url"`
	Data map[string][]BoxartImage `json:"data"`
}

// Platform is a TGDB platform such as "PC" or "Sony Playstation 2"
type Platform struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Alias string `json:"alias"`
}

// PlatformData maps platform IDs to platforms. TGDB wraps the map in a "data"
// key on some endpoints and not on others, and sends an empty map as [], so
// every shape is accepted; platforms only decorate results.
type PlatformData map[string]Platform

// UnmarshalJSON accepts {"data": {id: platform}}, {id: platform} and [].
func (p *PlatformData) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		*p = nil
		return nil
	}
	if data, ok := fields["data"]; ok {
		var platforms map[string]Platform
		if err := json.Unmarshal(data, &platforms); err != nil {
			*p = nil
			return nil
		}
		*p = platforms
		return nil
	}

	platforms := make(PlatformData, len(fields))
	for id, value := range fields {
		var platform Platform
		if err := json.Unmarshal(value, &platform); err == nil {
			platforms[id] = platform
		}
	}
	*p = platforms
	return nil
}

// Name returns the name of the platform with the given ID, or "" if unknown
func (p PlatformData) Name(id int) string {
	return p[fmt.Sprintf("%d", id)].Name
}

// IncludeData contains additional requested data (boxart and platforms)
type IncludeData struct {
	Boxart   BoxartData   `json:"boxart"`
	Platform PlatformData `json:"platform"`
}

// GamesResponse is the structure of the API response
type GamesResponse struct {
	Code   int    `json:"code"`
	Status string `json:"status"`
	Data   struct {
		Count int          `json:"count"`
		Games []GameResult `json:"games"`
	} `json:"data"`
	Include IncludeData `json:"include"`
}

// Client interacts with the TGDB API
type Client struct {
	httpClient *http.Client
	apiKey     string
}

// NewClient creates a new TGDB API client
func NewClient(apiKey string) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 10 * time.Second},
		apiKey:     apiKey,
	}
}

// DefaultClient creates a client using the TGDB_KEY environment variable
func DefaultClient() *Client {
	return NewClient(env.Get("TGDB_KEY").Value())
}

// IsActive returns true if the integration is configured (API key is present)
func (c *Client) IsActive() bool {
	return c.apiKey != ""
}

// SearchGames searches for games by name and includes their overviews, boxarts
// and platforms
func (c *Client) SearchGames(ctx context.Context, query string) (*GamesResponse, error) {
	reqURL, err := url.Parse(fmt.Sprintf("%s/Games/ByGameName", searchBaseURL))
	if err != nil {
		return nil, err
	}

	q := reqURL.Query()
	q.Add("name", query)
	reqURL.RawQuery = q.Encode()

	return c.gamesRequest(ctx, reqURL)
}

// GetGameByID fetches a single TGDB game by its identifier and includes its
// boxart and platform. It returns ErrNotFound when TGDB rejects the ID; an
// unknown numeric ID comes back as an empty result.
func (c *Client) GetGameByID(ctx context.Context, id string) (*GamesResponse, error) {
	reqURL, err := url.Parse(fmt.Sprintf("%s/Games/ByGameID", lookupBaseURL))
	if err != nil {
		return nil, err
	}

	q := reqURL.Query()
	q.Add("id", id)
	reqURL.RawQuery = q.Encode()

	return c.gamesRequest(ctx, reqURL)
}

func (c *Client) gamesRequest(ctx context.Context, reqURL *url.URL) (*GamesResponse, error) {
	if !c.IsActive() {
		return nil, fmt.Errorf("TGDB integration is not active")
	}

	q := reqURL.Query()
	q.Add("apikey", c.apiKey)
	q.Add("fields", "overview")
	q.Add("include", "boxart,platform")
	reqURL.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL.String(), nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotAcceptable:
		// TGDB answers 406 to a missing or malformed id
		return nil, ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("tgdb returned HTTP %d", resp.StatusCode)
	}

	var result GamesResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	if result.Code != 200 {
		return nil, fmt.Errorf("api error: %s", result.Status)
	}

	return &result, nil
}
