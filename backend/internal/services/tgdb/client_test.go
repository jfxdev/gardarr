package tgdb

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestDefaultClientUsesSecretFile(t *testing.T) {
	secretFile := t.TempDir() + "/tgdb-key"
	if err := os.WriteFile(secretFile, []byte("secret-api-key\n"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}
	t.Setenv("TGDB_KEY", "")
	t.Setenv("TGDB_KEY_FILE", secretFile)

	client := DefaultClient()
	if client.apiKey != "secret-api-key" {
		t.Errorf("expected API key from secret file, got %q", client.apiKey)
	}
}

func TestClientGetGameByID(t *testing.T) {
	client := NewClient("test-key")
	client.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			// ByGameID exists only in v1; v1.1/Games/ByGameID answers 404
			if req.URL.Host != "api.thegamesdb.net" || req.URL.Path != "/v1/Games/ByGameID" {
				t.Fatalf("unexpected path: %s", req.URL.Path)
			}
			if req.URL.Query().Get("id") != "123" {
				t.Fatalf("unexpected id query: %s", req.URL.Query().Get("id"))
			}
			if req.URL.Query().Get("include") != "boxart,platform" {
				t.Fatalf("expected boxart and platform include, got %s", req.URL.Query().Get("include"))
			}
			if req.URL.Query().Get("fields") != "overview" {
				t.Fatalf("expected overview fields, got %s", req.URL.Query().Get("fields"))
			}

			return &http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(strings.NewReader(`{
					"code": 200,
					"status": "Success",
					"data": {
						"count": 1,
						"games": [{"id": 123, "game_title": "Test Game", "release_date": "2024-01-01", "platform": 1, "overview": "Overview"}]
					},
					"include": {
						"boxart": {
							"base_url": {"large": "https://cdn.thegamesdb.net/images/large/"},
							"data": {"123": [{"side": "front", "filename": "boxart/test.jpg"}]}
						},
						"platform": {"1": {"id": 1, "name": "PC", "alias": "pc"}}
					}
				}`)),
				Header: http.Header{"Content-Type": []string{"application/json"}},
			}, nil
		}),
	}

	result, err := client.GetGameByID(context.Background(), "123")
	if err != nil {
		t.Fatalf("GetGameByID failed: %v", err)
	}
	if result == nil || len(result.Data.Games) != 1 {
		t.Fatalf("expected one game, got %#v", result)
	}
	if result.Data.Games[0].ID != 123 {
		t.Fatalf("expected ID 123, got %d", result.Data.Games[0].ID)
	}
	if name := result.Include.Platform.Name(1); name != "PC" {
		t.Fatalf("expected platform PC, got %q", name)
	}
}

func TestClientSearchGamesUsesV11(t *testing.T) {
	client := NewClient("test-key")
	client.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != "/v1.1/Games/ByGameName" {
				t.Fatalf("unexpected path: %s", req.URL.Path)
			}
			if req.URL.Query().Get("name") != "devil may cry 3" {
				t.Fatalf("unexpected name query: %s", req.URL.Query().Get("name"))
			}
			return jsonResponse(http.StatusOK, `{
				"code": 200,
				"status": "Success",
				"data": {"count": 1, "games": [{"id": 16, "game_title": "Devil May Cry 3", "platform": 11}]},
				"include": {"boxart": {"data": {}}, "platform": {"data": {"11": {"id": 11, "name": "Sony Playstation 2"}}}}
			}`), nil
		}),
	}

	result, err := client.SearchGames(context.Background(), "devil may cry 3")
	if err != nil {
		t.Fatalf("SearchGames failed: %v", err)
	}
	if name := result.Include.Platform.Name(11); name != "Sony Playstation 2" {
		t.Fatalf("expected platform from the data-wrapped include, got %q", name)
	}
}

func TestClientErrors(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		wantErr     string
		wantMissing bool
	}{
		{name: "invalid id", status: http.StatusNotAcceptable, wantMissing: true},
		{name: "server error", status: http.StatusBadGateway, wantErr: "tgdb returned HTTP 502"},
		{name: "api error", status: http.StatusOK, body: `{"code": 403, "status": "Invalid API key"}`, wantErr: "api error: Invalid API key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := NewClient("test-key")
			client.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return jsonResponse(tt.status, tt.body), nil
			})}

			_, err := client.GetGameByID(context.Background(), "abc")
			if err == nil {
				t.Fatal("expected an error")
			}
			if errors.Is(err, ErrNotFound) != tt.wantMissing {
				t.Fatalf("errors.Is(ErrNotFound) = %v, want %v (err %v)", !tt.wantMissing, tt.wantMissing, err)
			}
			if tt.wantErr != "" && err.Error() != tt.wantErr {
				t.Fatalf("expected %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}

func TestClientRequiresAPIKey(t *testing.T) {
	if _, err := NewClient("").GetGameByID(context.Background(), "1"); err == nil {
		t.Fatal("expected an error without an API key")
	}
}

func TestPlatformDataShapes(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "wrapped", raw: `{"data": {"1": {"id": 1, "name": "PC"}}}`, want: "PC"},
		{name: "plain", raw: `{"1": {"id": 1, "name": "PC"}}`, want: "PC"},
		{name: "empty array", raw: `[]`},
		{name: "empty wrapped array", raw: `{"data": []}`},
		{name: "bad entry", raw: `{"1": "PC"}`},
		{name: "null", raw: `null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var platforms PlatformData
			if err := json.Unmarshal([]byte(tt.raw), &platforms); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got := platforms.Name(1); got != tt.want {
				t.Fatalf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}
}

func TestClientGetGameByIDNotFound(t *testing.T) {
	client := NewClient("test-key")
	client.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(strings.NewReader(`{
					"code": 200,
					"status": "Success",
					"data": {"count": 0, "games": []},
					"include": {"boxart": {"base_url": {"large": "https://cdn.thegamesdb.net/images/large/"}, "data": {}}}
				}`)),
				Header: http.Header{"Content-Type": []string{"application/json"}},
			}, nil
		}),
	}

	result, err := client.GetGameByID(context.Background(), "404")
	if err != nil {
		t.Fatalf("GetGameByID failed: %v", err)
	}
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	if result.Data.Count != 0 || len(result.Data.Games) != 0 {
		t.Fatalf("expected empty result, got %#v", result.Data)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
