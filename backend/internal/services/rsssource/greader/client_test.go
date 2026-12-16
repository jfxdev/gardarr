package greader

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jfxdev/gardarr/internal/services/rsssource/reader"
)

const itemJSON = `{"items":[{"id":"tag:google.com,2005:reader/item/0005f1a2b3c4d5e6","title":"Example Release","published":1700000000,
"canonical":[{"href":"https://example.com/release"}],
"summary":{"content":"<a href=\"magnet:?xt=urn:btih:abc&amp;dn=x\">magnet</a>"},
"origin":{"streamId":"feed/7","title":"Example feed"}}]}`

type fakeServer struct {
	logins   atomic.Int32
	expireAt atomic.Int32 // the request number that gets a 401 once
	requests atomic.Int32
	lastPath atomic.Value
	lastForm atomic.Value
	tokens   atomic.Int32
	// noToken makes the reader lack reader/api/0/token; otherwise a POST
	// must carry the action token, as Miniflux requires.
	noToken atomic.Bool
}

func (f *fakeServer) handler(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/greader.php/accounts/ClientLogin", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.PostForm.Get("Email") != "alice" || r.PostForm.Get("Passwd") != "api-pass" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		n := f.logins.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("SID=x\nLSID=y\nAuth=token-" + strconv.Itoa(int(n)) + "\n"))
	})
	mux.HandleFunc("/api/greader.php/reader/api/0/token", func(w http.ResponseWriter, r *http.Request) {
		auth, ok := strings.CutPrefix(r.Header.Get("Authorization"), "GoogleLogin auth=")
		if f.noToken.Load() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.tokens.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("action-" + auth + "\n"))
	})
	mux.HandleFunc("/api/greader.php/reader/api/0/", func(w http.ResponseWriter, r *http.Request) {
		n := f.requests.Add(1)
		if n == f.expireAt.Load() || !strings.HasPrefix(r.Header.Get("Authorization"), "GoogleLogin auth=token-") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.lastPath.Store(r.URL.EscapedPath())
		if err := r.ParseForm(); err == nil {
			f.lastForm.Store(r.PostForm.Get("i"))
		}
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "GoogleLogin auth=")
		if r.Method == http.MethodPost && !f.noToken.Load() && r.PostForm.Get("T") != "action-"+auth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/tag/list"):
			_, _ = w.Write([]byte(`{"tags":[{"id":"user/-/state/com.google/starred"},{"id":"user/-/label/gardarr"},` +
				`{"id":"user/-/label/gardarr:1080p"},{"id":"user/-/label/gardarr:2160p hevc"},{"id":"user/-/label/gardarr:"},` +
				`{"id":"user/-/label/gardarrx:720p"},{"id":"user/-/label/other"}]}`))
		case strings.HasSuffix(r.URL.Path, "/subscription/list"):
			_, _ = w.Write([]byte(`{"subscriptions":[{"id":"feed/7","title":"Example feed","url":"https://example.com/rss"}]}`))
		default:
			_, _ = w.Write([]byte(itemJSON))
		}
	})
	return mux
}

func newTestClient(t *testing.T, password string) (*Client, *fakeServer) {
	t.Helper()
	fake := &fakeServer{}
	server := httptest.NewServer(fake.handler(t))
	t.Cleanup(server.Close)
	client, err := New(reader.Config{BaseURL: server.URL + "/api/greader.php/", Username: "alice", Secret: password}, server.Client())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return client, fake
}

func TestNewRejectsInvalidURL(t *testing.T) {
	for _, raw := range []string{"", "ftp://example.com", "example.com/api", "http://"} {
		if _, err := New(reader.Config{BaseURL: raw}, nil); err == nil {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
}

func TestListFeedsAndTest(t *testing.T) {
	client, _ := newTestClient(t, "api-pass")
	feeds, err := client.ListFeeds(context.Background())
	if err != nil {
		t.Fatalf("ListFeeds: %v", err)
	}
	if len(feeds) != 1 || feeds[0].ID != "feed/7" || feeds[0].Title != "Example feed" {
		t.Fatalf("unexpected feeds: %+v", feeds)
	}
	if err := client.Test(context.Background()); err != nil {
		t.Fatalf("Test: %v", err)
	}
}

func TestWrongPassword(t *testing.T) {
	client, _ := newTestClient(t, "wrong")
	err := client.Test(context.Background())
	if !errors.Is(err, errUnauthorized) || !errors.Is(err, reader.ErrUnavailable) {
		t.Fatalf("expected an unauthorized reader error, got %v", err)
	}
	if err.Error() != errUnauthorized.Error() {
		t.Fatalf("the message must be kept, got %q", err.Error())
	}
}

func TestPostCarriesActionToken(t *testing.T) {
	client, fake := newTestClient(t, "api-pass")
	for range 2 {
		if _, err := client.GetItem(context.Background(), "1673055986570726"); err != nil {
			t.Fatalf("GetItem: %v", err)
		}
	}
	if fake.tokens.Load() != 1 {
		t.Fatalf("the action token is read once per login, got %d reads", fake.tokens.Load())
	}
}

func TestPostWithoutTokenEndpoint(t *testing.T) {
	client, fake := newTestClient(t, "api-pass")
	fake.noToken.Store(true)
	if _, err := client.GetItem(context.Background(), "1673055986570726"); err != nil {
		t.Fatalf("a reader without the token endpoint still serves POST: %v", err)
	}
}

func TestGetItemRejectsInvalidID(t *testing.T) {
	client, _ := newTestClient(t, "api-pass")
	_, err := client.GetItem(context.Background(), "abc")
	if !errors.Is(err, reader.ErrInvalidItemID) || errors.Is(err, reader.ErrUnavailable) {
		t.Fatalf("expected ErrInvalidItemID, got %v", err)
	}
}

func TestListTriggeredEscapesLabelAndConvertsItems(t *testing.T) {
	client, fake := newTestClient(t, "api-pass")
	items, err := client.ListTriggered(context.Background(), "user/-/label/to download", 20)
	if err != nil {
		t.Fatalf("ListTriggered: %v", err)
	}
	if got := fake.lastPath.Load(); got != "/api/greader.php/reader/api/0/stream/contents/user/-/label/to%20download" {
		t.Fatalf("unexpected path %v", got)
	}
	if len(items) != 1 {
		t.Fatalf("expected one item, got %d", len(items))
	}
	item := items[0]
	if item.ID != "tag:google.com,2005:reader/item/0005f1a2b3c4d5e6" || item.FeedID != "feed/7" || item.Link != "https://example.com/release" {
		t.Fatalf("unexpected item %+v", item)
	}
	if !strings.Contains(item.Content, "magnet:?xt=urn:btih:abc") {
		t.Fatalf("content lost: %q", item.Content)
	}
}

func TestGetItemAcceptsShortIDAndReloginsOnExpiredToken(t *testing.T) {
	client, fake := newTestClient(t, "api-pass")
	if _, err := client.ListFeeds(context.Background()); err != nil {
		t.Fatalf("ListFeeds: %v", err)
	}
	fake.expireAt.Store(2)
	// 0x0005f1a2b3c4d5e6 in decimal
	item, err := client.GetItem(context.Background(), "1673055986570726")
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if item.ID != "tag:google.com,2005:reader/item/0005f1a2b3c4d5e6" {
		t.Fatalf("unexpected id %s", item.ID)
	}
	if got := fake.lastForm.Load(); got != item.ID {
		t.Fatalf("expected long id to be sent, got %v", got)
	}
	if fake.logins.Load() != 2 {
		t.Fatalf("expected a second login after 401, got %d", fake.logins.Load())
	}
	if fake.tokens.Load() != 2 {
		t.Fatalf("the new login needs a new action token, got %d reads", fake.tokens.Load())
	}
}

func TestGetItemNotFound(t *testing.T) {
	client, _ := newTestClient(t, "api-pass")
	if _, err := client.GetItem(context.Background(), "tag:google.com,2005:reader/item/00000000000000ff"); !errors.Is(err, reader.ErrItemNotFound) {
		t.Fatalf("expected ErrItemNotFound, got %v", err)
	}
}

func TestNormalizeItemID(t *testing.T) {
	tests := map[string]string{
		"1673055986570726": "tag:google.com,2005:reader/item/0005f1a2b3c4d5e6",
		"tag:google.com,2005:reader/item/5F1A2B3C4D5E6": "tag:google.com,2005:reader/item/0005f1a2b3c4d5e6",
	}
	for in, want := range tests {
		got, err := NormalizeItemID(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeItemID(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "tag:google.com,2005:reader/item/zz"} {
		if _, err := NormalizeItemID(bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}

func TestListTriggerVariants(t *testing.T) {
	client, _ := newTestClient(t, "api-pass")
	variants, err := client.ListTriggerVariants(context.Background(), "")
	if err != nil {
		t.Fatalf("ListTriggerVariants: %v", err)
	}
	want := []reader.TriggerVariant{
		{Stream: "user/-/label/gardarr"},
		{Stream: "user/-/label/gardarr:1080p", Profile: "1080p"},
		{Stream: "user/-/label/gardarr:2160p hevc", Profile: "2160p hevc"},
	}
	if fmt.Sprint(variants) != fmt.Sprint(want) {
		t.Fatalf("variants = %+v, want %+v", variants, want)
	}

	starred, err := client.ListTriggerVariants(context.Background(), StarredTrigger)
	if err != nil || len(starred) != 1 || starred[0].Stream != StarredTrigger {
		t.Fatalf("a non-label trigger has no variants: %+v %v", starred, err)
	}
}
