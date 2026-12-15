package tmdb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func clientAnswering(t *testing.T, wantPath string, status int, body string) *Client {
	t.Helper()
	client := NewClient("test-key")
	client.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != wantPath {
			t.Fatalf("unexpected path: %s", req.URL.Path)
		}
		return &http.Response{
			StatusCode: status,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"application/json"}},
		}, nil
	})}
	return client
}

func TestClientGetByID(t *testing.T) {
	client := clientAnswering(t, "/3/movie/604079", http.StatusOK, `{"id": 604079, "title": "The Long Walk", "release_date": "2025-09-10"}`)

	result, err := client.GetByID(context.Background(), "movie", "604079")
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if result.Title != "The Long Walk" || result.MediaType != "movie" {
		t.Fatalf("unexpected result %#v", result)
	}
}

func TestClientGetByIDErrors(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		wantMissing bool
		wantErr     string
	}{
		{name: "unknown id", status: http.StatusNotFound, wantMissing: true},
		{name: "server error", status: http.StatusServiceUnavailable, wantErr: "tmdb returned HTTP 503"},
		{name: "bad key", status: http.StatusUnauthorized, wantErr: "tmdb returned HTTP 401"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := clientAnswering(t, "/3/movie/999999999", tt.status, `{}`)

			_, err := client.GetByID(context.Background(), "movie", "999999999")
			if err == nil {
				t.Fatal("expected an error")
			}
			if got := errors.Is(err, ErrNotFound); got != tt.wantMissing {
				t.Fatalf("errors.Is(ErrNotFound) = %v, want %v (err %v)", got, tt.wantMissing, err)
			}
			if tt.wantErr != "" && err.Error() != tt.wantErr {
				t.Fatalf("expected %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}

func TestClientGetByIDRejectsUnknownMediaType(t *testing.T) {
	if _, err := NewClient("test-key").GetByID(context.Background(), "person", "1"); err == nil {
		t.Fatal("expected an error for an unknown media type")
	}
}

func TestClientSearchMultiStatusError(t *testing.T) {
	client := clientAnswering(t, "/3/search/multi", http.StatusInternalServerError, `{}`)

	if _, err := client.SearchMulti(context.Background(), "the long walk"); err == nil || err.Error() != "tmdb returned HTTP 500" {
		t.Fatalf("expected HTTP 500 error, got %v", err)
	}
}

func TestClientRequiresAPIKey(t *testing.T) {
	client := NewClient("")
	if _, err := client.SearchMulti(context.Background(), "x"); err == nil {
		t.Fatal("expected SearchMulti to fail without an API key")
	}
	if _, err := client.GetByID(context.Background(), "movie", "1"); err == nil {
		t.Fatal("expected GetByID to fail without an API key")
	}
}
