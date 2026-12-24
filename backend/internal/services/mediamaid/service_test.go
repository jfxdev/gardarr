package mediamaid

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	cryptoService "github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testKey = "MTIzNDU2Nzg5MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTI="

type fakeWorkers struct {
	files []*entities.TaskFile
	err   error
}

func (f fakeWorkers) ListWorkerTaskFiles(context.Context, string, string) ([]*entities.TaskFile, error) {
	return f.files, f.err
}

type recorder struct {
	mu     sync.Mutex
	events []*entities.Event
}

func (r *recorder) Record(_ context.Context, event *entities.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
	return nil
}

func (r *recorder) last(t *testing.T) *entities.Event {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	require.NotEmpty(t, r.events)
	return r.events[len(r.events)-1]
}

// fakeMediaMaid answers like Media Maid and keeps what it was sent.
type fakeMediaMaid struct {
	server  *httptest.Server
	mu      sync.Mutex
	bodies  []map[string]any
	auth    []string
	status  int
	results string
}

func newFakeMediaMaid(t *testing.T) *fakeMediaMaid {
	t.Helper()
	f := &fakeMediaMaid{status: http.StatusOK, results: `{"results":[{"source":"Movie","status":"linked"}]}`}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		if r.URL.Path == "/api/v1/info" {
			_, _ = w.Write([]byte(`{"version":"1"}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.bodies = append(f.bodies, body)
		w.WriteHeader(f.status)
		_, _ = io.WriteString(w, f.results)
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeMediaMaid) lastBody(t *testing.T) map[string]any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(t, f.bodies)
	return f.bodies[len(f.bodies)-1]
}

func (f *fakeMediaMaid) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bodies)
}

type harness struct {
	svc     *Service
	db      *database.Database
	rec     *recorder
	mm      *fakeMediaMaid
	workers *fakeWorkers
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", testKey)
	crypto, err := cryptoService.NewCryptoService()
	require.NoError(t, err)
	db := database.SetupTestDB(t, &models.MediaMaidConfig{}, &models.TaskMetadata{})
	rec := &recorder{}
	workers := &fakeWorkers{files: []*entities.TaskFile{{Name: "Movie.2010.1080p/movie.mkv"}, {Name: "Movie.2010.1080p/movie.srt"}}}
	svc := NewService(make(chan *entities.Event), db, crypto, workers, rec)
	return &harness{svc: svc, db: db, rec: rec, mm: newFakeMediaMaid(t), workers: workers}
}

func (h *harness) configure(t *testing.T, mutate func(*UpdateInput)) {
	t.Helper()
	enabled, url, token := true, h.mm.server.URL, "secret-token"
	categories := []entities.MediaMaidCategoryKind{{Category: "Movies", Kind: "movie"}, {Category: "Shows", Kind: "episode"}}
	input := UpdateInput{Enabled: &enabled, URL: &url, Token: &token, CategoryKinds: &categories}
	if mutate != nil {
		mutate(&input)
	}
	_, err := h.svc.UpdateSettings(context.Background(), input)
	require.NoError(t, err)
}

func completed(category string) *entities.Event {
	return &entities.Event{
		UUID:     uuid.New(),
		WorkerID: uuid.New(),
		Type:     constants.EventTypeTorrentCompleted,
		TaskHash: "abc123",
		Metadata: map[string]interface{}{"name": "Movie.2010.1080p", "category": category, "directory": "/downloads/movies"},
	}
}

func TestHandleCompletedSendsAutomaticWithoutMetadata(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)

	h.svc.handleCompleted(context.Background(), completed("movies"))

	body := h.mm.lastBody(t)
	assert.Equal(t, map[string]any{"path": "/downloads/movies/Movie.2010.1080p", "automatic": true}, body)
	event := h.rec.last(t)
	assert.Equal(t, constants.EventTypeMediaMaidOrganized, event.Type)
	assert.Equal(t, "abc123", event.TaskHash)
	assert.Equal(t, "organized", event.NewValue)
	assert.Equal(t, []string{"Bearer secret-token"}, h.mm.auth)
}

func TestHandleCompletedSendsManualIdentificationFromMetadata(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)
	require.NoError(t, h.db.DB.Create(&models.TaskMetadata{TaskHash: "abc123", Name: "Inception", ReleaseDate: "2010-07-16", Source: "tmdb", ExternalID: "movie:27205"}).Error)

	h.svc.handleCompleted(context.Background(), completed("Movies"))

	body := h.mm.lastBody(t)
	assert.Equal(t, "movie", body["kind"])
	assert.EqualValues(t, 27205, body["tmdb_id"])
	assert.Equal(t, "Inception", body["title"])
	assert.EqualValues(t, 2010, body["year"])
	assert.NotContains(t, body, "automatic", "Media Maid rejects automatic together with an identification")
}

func TestHandleCompletedSkipsTMDBIDOfOtherMediaType(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)
	require.NoError(t, h.db.DB.Create(&models.TaskMetadata{TaskHash: "abc123", Name: "Some Show", ReleaseDate: "2011", Source: "tmdb", ExternalID: "tv:1399"}).Error)

	h.svc.handleCompleted(context.Background(), completed("movies"))

	body := h.mm.lastBody(t)
	assert.Equal(t, "movie", body["kind"])
	assert.NotContains(t, body, "tmdb_id")
	assert.Equal(t, "Some Show", body["title"])
}

func TestHandleCompletedIgnoresUnmappedDisabledAndEmptyCategory(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)
	ctx := context.Background()

	h.svc.handleCompleted(ctx, completed("games"))
	h.svc.handleCompleted(ctx, completed(""))
	assert.Zero(t, h.mm.requests())
	assert.Empty(t, h.rec.events)

	disabled := false
	h.configure(t, func(in *UpdateInput) { in.Enabled = &disabled })
	h.svc.handleCompleted(ctx, completed("movies"))
	assert.Zero(t, h.mm.requests())
	assert.Empty(t, h.rec.events)
}

func TestHandleCompletedDisabledByDefault(t *testing.T) {
	h := newHarness(t)
	h.svc.handleCompleted(context.Background(), completed("movies"))
	assert.Zero(t, h.mm.requests())
	assert.Empty(t, h.rec.events)
}

func TestHandleCompletedAppliesPathMapping(t *testing.T) {
	h := newHarness(t)
	h.configure(t, func(in *UpdateInput) {
		mappings := []entities.MediaMaidPathMapping{{From: "/downloads", To: "/data/torrents"}, {From: "/downloads/movies", To: "/mm/movies"}}
		in.PathMappings = &mappings
	})

	h.svc.handleCompleted(context.Background(), completed("movies"))

	assert.Equal(t, "/mm/movies/Movie.2010.1080p", h.mm.lastBody(t)["path"])
}

func TestHandleCompletedRecordsFailures(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(*harness)
		wantErr string
	}{
		{"HTTP error", func(h *harness) {
			h.mm.status = http.StatusBadGateway
			h.mm.results = `{"error":"metadata_unavailable"}`
		}, "metadata_unavailable"},
		{"file skipped", func(h *harness) { h.mm.results = `{"results":[{"status":"skipped","reason":"unidentified_title"}]}` }, "skipped: unidentified_title"},
		{"file conflict", func(h *harness) {
			h.mm.results = `{"results":[{"status":"linked"},{"status":"conflict","error":"exists"}]}`
		}, "conflict: exists"},
		{"no results", func(h *harness) { h.mm.results = `{"results":[]}` }, "no files"},
		{"files unavailable", func(h *harness) { h.workers.err = errors.New("worker offline") }, "worker offline"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.configure(t, nil)
			tt.prepare(h)

			h.svc.handleCompleted(context.Background(), completed("movies"))

			event := h.rec.last(t)
			assert.Equal(t, constants.EventTypeMediaMaidFailed, event.Type)
			assert.Contains(t, event.Metadata["error"], tt.wantErr)
		})
	}
}

func TestHandleCompletedUnreachableMediaMaidDoesNotLeakURL(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)
	h.mm.server.Close()

	h.svc.handleCompleted(context.Background(), completed("movies"))

	event := h.rec.last(t)
	assert.Equal(t, constants.EventTypeMediaMaidFailed, event.Type)
	assert.Equal(t, "Media Maid is unreachable", event.Metadata["error"])
}

func TestUpdateSettingsValidatesBeforeWriting(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)
	ctx := context.Background()
	badURL := "ftp://example.com"
	disabled := false

	_, err := h.svc.UpdateSettings(ctx, UpdateInput{Enabled: &disabled, URL: &badURL})
	require.Error(t, err)
	assert.True(t, IsValidationError(err))

	cfg, err := h.svc.Settings(ctx)
	require.NoError(t, err)
	assert.True(t, cfg.Enabled, "a rejected update must not change other fields")
	assert.Equal(t, h.mm.server.URL, cfg.URL)
}

func TestUpdateSettingsRules(t *testing.T) {
	ctx := context.Background()
	yes := true
	tests := []struct {
		name  string
		input UpdateInput
	}{
		{"enable without url and token", UpdateInput{Enabled: &yes}},
		{"url with credentials", UpdateInput{URL: ptr("http://user:pass@host")}},
		{"url with query", UpdateInput{URL: ptr("http://host/?a=b")}},
		{"url without host", UpdateInput{URL: ptr("http://")}},
		{"unknown kind", UpdateInput{CategoryKinds: &[]entities.MediaMaidCategoryKind{{Category: "x", Kind: "game"}}}},
		{"empty category", UpdateInput{CategoryKinds: &[]entities.MediaMaidCategoryKind{{Category: " ", Kind: "movie"}}}},
		{"duplicate category", UpdateInput{CategoryKinds: &[]entities.MediaMaidCategoryKind{{Category: "Movies", Kind: "movie"}, {Category: "movies", Kind: "episode"}}}},
		{"empty path", UpdateInput{PathMappings: &[]entities.MediaMaidPathMapping{{From: "/a", To: ""}}}},
		{"duplicate path", UpdateInput{PathMappings: &[]entities.MediaMaidPathMapping{{From: "/a", To: "/b"}, {From: "/a", To: "/c"}}}},
		{"control char in token", UpdateInput{Token: ptr("bad\ntoken")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			_, err := h.svc.UpdateSettings(ctx, tt.input)
			require.Error(t, err)
			assert.True(t, IsValidationError(err), err.Error())
		})
	}
}

func TestUpdateSettingsKeepsTokenWhenEmptyAndHidesIt(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)
	ctx := context.Background()

	empty := ""
	cfg, err := h.svc.UpdateSettings(ctx, UpdateInput{Token: &empty})
	require.NoError(t, err)
	assert.NotEmpty(t, cfg.EncryptedToken)
	assert.NotContains(t, cfg.EncryptedToken, "secret-token")
	require.NoError(t, h.svc.Test(ctx), "the original token is still used")

	trailing := h.mm.server.URL + "/"
	cfg, err = h.svc.UpdateSettings(ctx, UpdateInput{URL: &trailing})
	require.NoError(t, err)
	assert.Equal(t, h.mm.server.URL, cfg.URL)
}

func TestTest(t *testing.T) {
	h := newHarness(t)
	assert.ErrorIs(t, h.svc.Test(context.Background()), ErrNotConfigured)

	h.configure(t, nil)
	require.NoError(t, h.svc.Test(context.Background()))

	wrong := "wrong-token"
	_, err := h.svc.UpdateSettings(context.Background(), UpdateInput{Token: &wrong})
	require.NoError(t, err)
	err = h.svc.Test(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unauthorized")
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("redirect followed with Authorization %q", r.Header.Get("Authorization"))
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	err := newClient(redirector.URL, "secret-token").Info(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "307")
}

func TestStartForwardsOnlyCompletedEvents(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)
	ch := make(chan *entities.Event, 4)
	h.svc.eventChan = ch
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.svc.Start(ctx)

	ch <- &entities.Event{Type: constants.EventTypeTorrentAdded, TaskHash: "x", Metadata: map[string]interface{}{"category": "movies"}}
	ch <- &entities.Event{Type: constants.EventTypeMediaMaidOrganized, TaskHash: "x", Metadata: map[string]interface{}{"category": "movies"}}
	ch <- nil
	ch <- completed("movies")

	require.Eventually(t, func() bool { h.rec.mu.Lock(); defer h.rec.mu.Unlock(); return len(h.rec.events) == 1 }, 3*time.Second, 10*time.Millisecond)
	assert.Equal(t, 1, h.mm.requests())
}

func TestResolveContentPath(t *testing.T) {
	file := func(names ...string) []*entities.TaskFile {
		out := make([]*entities.TaskFile, 0, len(names))
		for _, name := range names {
			out = append(out, &entities.TaskFile{Name: name})
		}
		return out
	}
	tests := []struct {
		name    string
		files   []*entities.TaskFile
		want    string
		wantErr bool
	}{
		{"single file", file("movie.mkv"), "/dl/movie.mkv", false},
		{"folder", file("Show.S01/e1.mkv", "Show.S01/e2.mkv"), "/dl/Show.S01", false},
		{"windows separators", file(`Show.S01\e1.mkv`, `Show.S01\e2.mkv`), "/dl/Show.S01", false},
		{"loose files without folder", file("a.mkv", "b.mkv"), "", true},
		{"no files", nil, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveContentPath("/dl", tt.files)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMapPath(t *testing.T) {
	mappings := []entities.MediaMaidPathMapping{{From: "/downloads", To: "/data"}, {From: "/downloads/tv/", To: "/mm/tv/"}}
	tests := []struct{ in, want string }{
		{"/downloads/movies/Movie", "/data/movies/Movie"},
		{"/downloads/tv/Show", "/mm/tv/Show"},
		{"/downloads2/other", "/downloads2/other"},
		{"/elsewhere/x", "/elsewhere/x"},
		{`\downloads\movies\Movie`, "/data/movies/Movie"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, mapPath(mappings, tt.in), tt.in)
	}
	assert.Equal(t, "/a/b", mapPath(nil, "/a/b"))
}

func TestReleaseYear(t *testing.T) {
	assert.Equal(t, 2010, releaseYear("2010-07-16"))
	assert.Equal(t, 1999, releaseYear("1999"))
	assert.Zero(t, releaseYear(""))
	assert.Zero(t, releaseYear("abcd"))
	assert.Zero(t, releaseYear("1500-01-01"))
}

func TestBuildRequestDropsInvalidTitle(t *testing.T) {
	req := buildRequest("/p", "movie", &models.TaskMetadata{Name: "bad\x00title"})
	assert.True(t, req.Automatic)
	assert.Empty(t, req.Kind)
}

func ptr[T any](v T) *T { return &v }

func TestTransportErrorsDoNotLeakURL(t *testing.T) {
	for _, err := range []error{
		&url.Error{Op: "Post", URL: "http://secret-host:8080/api/v1/organize", Err: context.DeadlineExceeded},
		&url.Error{Op: "Post", URL: "http://secret-host:8080/api/v1/organize", Err: context.Canceled},
		&url.Error{Op: "Post", URL: "http://secret-host:8080/api/v1/organize", Err: errors.New("connection refused")},
	} {
		got := transportError(err)
		assert.NotContains(t, got.Error(), "secret-host")
	}
	assert.ErrorIs(t, transportError(&url.Error{Err: context.DeadlineExceeded}), context.DeadlineExceeded)
	assert.ErrorIs(t, transportError(&url.Error{Err: context.Canceled}), context.Canceled)
}

func TestTruncatedResponseIsAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"results":[`)
	}))
	defer server.Close()

	c := newClient(server.URL, "t")
	require.Error(t, c.Info(context.Background()))
	_, err := c.Organize(context.Background(), organizeRequest{Path: "/x", Automatic: true})
	require.Error(t, err)
}

func TestRejectCompletedRecordsFailureForMappedTorrentsOnly(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	h.svc.rejectCompleted(ctx, completed("movies"))
	assert.Empty(t, h.rec.events, "disabled integration records nothing")

	h.configure(t, nil)
	h.svc.rejectCompleted(ctx, completed("games"))
	assert.Empty(t, h.rec.events, "unmapped category records nothing")

	h.svc.rejectCompleted(ctx, completed("movies"))
	event := h.rec.last(t)
	assert.Equal(t, constants.EventTypeMediaMaidFailed, event.Type)
	assert.Equal(t, "Media Maid queue is full", event.Metadata["error"])
}

func TestEnqueueRecordsFailureWhenQueueIsFull(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)
	h.svc.jobs = make(chan *entities.Event) // unbuffered and never drained: always full

	h.svc.enqueue(context.Background(), completed("movies"))

	require.Eventually(t, func() bool { h.rec.mu.Lock(); defer h.rec.mu.Unlock(); return len(h.rec.events) == 1 }, 3*time.Second, 10*time.Millisecond)
	event := h.rec.last(t)
	assert.Equal(t, constants.EventTypeMediaMaidFailed, event.Type)
	assert.Equal(t, "Media Maid queue is full", event.Metadata["error"])
}

func TestEnqueueQueuesWhenThereIsRoom(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)

	h.svc.enqueue(context.Background(), completed("movies"))

	assert.Len(t, h.svc.jobs, 1)
	assert.Empty(t, h.rec.events)
}

func TestUpdateSettingsRejectsMergedStateThatBreaksEnabled(t *testing.T) {
	h := newHarness(t)
	h.configure(t, nil)
	empty := ""

	_, err := h.svc.UpdateSettings(context.Background(), UpdateInput{URL: &empty})

	assert.ErrorIs(t, err, ErrNotConfigured)
	cfg, err := h.svc.Settings(context.Background())
	require.NoError(t, err)
	assert.Equal(t, h.mm.server.URL, cfg.URL)
}
