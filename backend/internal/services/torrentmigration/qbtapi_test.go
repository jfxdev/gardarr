package torrentmigration

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scriptedServer answers each path with a handler and records the calls
type scriptedServer struct {
	*httptest.Server
	mu    sync.Mutex
	calls []string
}

func newScriptedServer(t *testing.T, handlers map[string]http.HandlerFunc) (*scriptedServer, *apiClient) {
	t.Helper()
	s := &scriptedServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.calls = append(s.calls, r.URL.Path)
		s.mu.Unlock()
		if handler := handlers[r.URL.Path]; handler != nil {
			handler(w, r)
			return
		}
		if r.URL.Path == "/api/v2/auth/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "x", Path: "/", HttpOnly: true, Secure: true})
			_, _ = io.WriteString(w, "Ok.")
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(s.Close)
	client, err := newAPIClient(&entities.WorkerConnection{URL: s.URL + "/", Username: "u", Password: "p"})
	require.NoError(t, err)
	return s, client
}

func (s *scriptedServer) count(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, call := range s.calls {
		if call == path {
			n++
		}
	}
	return n
}

func ok200(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "Ok.") }

func TestAPIClientFallsBackToQBittorrent4Endpoints(t *testing.T) {
	s, client := newScriptedServer(t, map[string]http.HandlerFunc{
		"/api/v2/torrents/resume": ok200,
		"/api/v2/torrents/pause":  ok200,
	})
	ctx := context.Background()
	require.NoError(t, client.start(ctx, "h"))
	require.NoError(t, client.stop(ctx, "h"))
	assert.Equal(t, 1, s.count("/api/v2/torrents/start"))
	assert.Equal(t, 1, s.count("/api/v2/torrents/resume"))
	assert.Equal(t, 1, s.count("/api/v2/torrents/pause"))
	assert.Equal(t, 1, s.count("/api/v2/auth/login"), "one session serves every call")
}

func TestAPIClientLogsInAgainWhenTheSessionExpires(t *testing.T) {
	expired := true
	s, client := newScriptedServer(t, map[string]http.HandlerFunc{
		"/api/v2/torrents/recheck": func(w http.ResponseWriter, r *http.Request) {
			if expired {
				expired = false
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			ok200(w, r)
		},
	})
	require.NoError(t, client.recheck(context.Background(), "h"))
	assert.Equal(t, 2, s.count("/api/v2/auth/login"))
	assert.Equal(t, 2, s.count("/api/v2/torrents/recheck"))
}

func TestAPIClientGivesUpWhenTheSessionIsRefused(t *testing.T) {
	_, client := newScriptedServer(t, map[string]http.HandlerFunc{
		"/api/v2/torrents/recheck": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "Forbidden", http.StatusForbidden)
		},
	})
	err := client.recheck(context.Background(), "h")
	assert.ErrorContains(t, err, "rejected the session")
}

func TestAPIClientLoginFailures(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"fails body":   func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "Fails.") },
		"401":          func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
		"banned (403)": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) },
	} {
		t.Run(name, func(t *testing.T) {
			_, client := newScriptedServer(t, map[string]http.HandlerFunc{"/api/v2/auth/login": handler})
			_, err := client.torrent(context.Background(), "h")
			assert.ErrorContains(t, err, "login failed")
		})
	}

	t.Run("5.2 answers 204", func(t *testing.T) {
		_, client := newScriptedServer(t, map[string]http.HandlerFunc{
			"/api/v2/auth/login":    func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
			"/api/v2/torrents/info": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "[]") },
		})
		got, err := client.torrent(context.Background(), "h")
		require.NoError(t, err)
		assert.Nil(t, got)
	})
}

func TestAPIClientStatusErrors(t *testing.T) {
	_, client := newScriptedServer(t, map[string]http.HandlerFunc{
		"/api/v2/torrents/createCategory": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "exists", http.StatusConflict)
		},
		"/api/v2/torrents/setCategory": ok200,
		"/api/v2/torrents/rename": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "bad name", http.StatusBadRequest)
		},
		"/api/v2/torrents/info": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{not json") },
		"/api/v2/torrents/add":  func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "Fails.") },
	})
	ctx := context.Background()
	assert.NoError(t, client.setCategory(ctx, "h", "games"), "an existing category is fine")

	err := client.rename(ctx, "h", "x")
	assert.True(t, hasStatus(err, http.StatusBadRequest))
	assert.ErrorContains(t, err, "bad name")

	_, err = client.torrent(ctx, "h")
	assert.ErrorContains(t, err, "decode")

	assert.ErrorContains(t, client.add(ctx, addOptions{TorrentFile: []byte(testTorrent)}), "refused")
}

func TestAPIClientRefreshInterval(t *testing.T) {
	for body, want := range map[string]time.Duration{
		`{"refresh_interval":500}`:    500 * time.Millisecond,
		`{"refresh_interval":999999}`: 30 * time.Second,
		`{}`:                          1500 * time.Millisecond,
		`not json`:                    1500 * time.Millisecond,
	} {
		_, client := newScriptedServer(t, map[string]http.HandlerFunc{
			"/api/v2/app/preferences": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) },
		})
		assert.Equal(t, want, client.refreshInterval(context.Background()), body)
	}
}

func TestSameIdentity(t *testing.T) {
	snap := &snapshot{Hash: "aa", InfoHashV1: "aa", InfoHashV2: "bb", TotalSize: 30}
	tests := []struct {
		name    string
		torrent qbtTorrent
		wantErr string
	}{
		{"same", qbtTorrent{Hash: "AA", InfoHashV1: "aa", InfoHashV2: "BB", TotalSize: 30}, ""},
		{"unknown fields are skipped", qbtTorrent{Hash: "aa"}, ""},
		{"other hash", qbtTorrent{Hash: "cc"}, "hash cc"},
		{"other v2", qbtTorrent{Hash: "aa", InfoHashV2: "dd"}, "info-hash dd"},
		{"other size", qbtTorrent{Hash: "aa", TotalSize: 31}, "total size 31"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := sameIdentity(snap, &tt.torrent)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, CodeIdentityMismatch, codeOf(err))
		})
	}
}

func TestSameLayout(t *testing.T) {
	want := []snapshotFile{{Index: 0, Name: "a", Size: 1}, {Index: 1, Name: "b", Size: 2}}
	assert.NoError(t, sameLayout(want, []qbtFile{{Index: 1, Name: "b", Size: 2}, {Index: 0, Name: "a", Size: 1}}, true))
	assert.NoError(t, sameLayout(want, []qbtFile{{Index: 0, Name: "x", Size: 1}, {Index: 1, Name: "b", Size: 2}}, false))
	assert.ErrorContains(t, sameLayout(want, []qbtFile{{Index: 0, Name: "x", Size: 1}, {Index: 1, Name: "b", Size: 2}}, true), `"x" on the destination`)
	assert.ErrorContains(t, sameLayout(want, []qbtFile{{Index: 0, Name: "a", Size: 1}}, true), "lists 1 files")
	assert.ErrorContains(t, sameLayout(want, []qbtFile{{Index: 0, Name: "a", Size: 1}, {Index: 1, Name: "b", Size: 3}}, true), "file 1 (b) differs")
}

func TestSmallHelpers(t *testing.T) {
	assert.Equal(t, 100.0, progressOf(0, 0))
	assert.Equal(t, 50.0, progressOf(5, 10))
	assert.Equal(t, 100.0, progressOf(11, 10))
	assert.Equal(t, []string{"a", "b c"}, splitTags(" a, ,b c,"))
	assert.Nil(t, splitTags(""))
	yes, no := true, false
	assert.Equal(t, &no, cmpOr(nil, &no, &yes))
	assert.Nil(t, cmpOr[bool](nil, nil))
	for peer, valid := range map[string]bool{"1.2.3.4:6881": true, "[::1]:1": true, "host:65535": true, "host:0": false, "host:65536": false, "host": false, ":80": false, "a|b:1": false} {
		assert.Equal(t, valid, validPeer(peer), peer)
	}
	assert.True(t, isInfoHash("0123456789abcdef0123456789abcdef01234567"))
	assert.False(t, isInfoHash("0123456789ABCDEF0123456789abcdef01234567"), "callers lowercase first")
}
