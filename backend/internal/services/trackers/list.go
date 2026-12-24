package trackers

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultListURL is the "best" list of ngosang/trackerslist.
	DefaultListURL = "https://raw.githubusercontent.com/ngosang/trackerslist/master/trackers_best.txt"

	listCacheTTL     = 6 * time.Hour
	listFetchTimeout = 15 * time.Second
	maxListBytes     = 1 << 20
	maxListTrackers  = 200
)

var listSchemes = map[string]bool{"http": true, "https": true, "udp": true, "ws": true, "wss": true}

// ErrListUnavailable means the public tracker list could not be fetched.
var ErrListUnavailable = errors.New("the tracker list is unavailable")

// ErrEmptyList means the tracker list was fetched but holds no usable tracker.
var ErrEmptyList = errors.New("the tracker list has no valid tracker")

// listFetcher downloads the public tracker list and keeps it for a while, so a
// batch of torrents or a periodic rule does not hit the list host each time.
type listFetcher struct {
	client *http.Client
	ttl    time.Duration
	now    func() time.Time

	mu        sync.Mutex
	url       string
	trackers  []string
	fetchedAt time.Time
}

func newListFetcher() *listFetcher {
	return &listFetcher{client: &http.Client{Timeout: listFetchTimeout}, ttl: listCacheTTL, now: time.Now}
}

// Get returns the trackers of the list at listURL. A fresh cached copy is used
// as is; when a refresh fails, an older copy of the same list is returned
// instead of the error.
func (f *listFetcher) Get(ctx context.Context, listURL string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	cached := f.url == listURL && len(f.trackers) > 0
	if cached && f.now().Sub(f.fetchedAt) < f.ttl {
		return append([]string(nil), f.trackers...), nil
	}

	trackers, err := f.fetch(ctx, listURL)
	if err != nil {
		if cached {
			return append([]string(nil), f.trackers...), nil
		}
		return nil, fmt.Errorf("%w: %v", ErrListUnavailable, err)
	}
	f.url, f.trackers, f.fetchedAt = listURL, trackers, f.now()
	return append([]string(nil), trackers...), nil
}

func (f *listFetcher) fetch(ctx context.Context, listURL string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid tracker list url: %w", err)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch the tracker list: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to fetch the tracker list: status %d", resp.StatusCode)
	}
	return parseList(io.LimitReader(resp.Body, maxListBytes))
}

// parseList reads one tracker URL per line, skipping blanks, comments,
// duplicates and anything that is not an announce URL.
func parseList(r io.Reader) ([]string, error) {
	var trackers []string
	seen := map[string]bool{}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || !validTrackerURL(line) {
			continue
		}
		key := trackerKey(line)
		if seen[key] {
			continue
		}
		seen[key] = true
		trackers = append(trackers, line)
		if len(trackers) == maxListTrackers {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to read the tracker list: %w", err)
	}
	if len(trackers) == 0 {
		return nil, ErrEmptyList
	}
	return trackers, nil
}

func validTrackerURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && listSchemes[strings.ToLower(parsed.Scheme)] && parsed.Hostname() != ""
}

// trackerKey normalises a tracker URL for comparison: case-insensitive scheme
// and host, and no trailing slash.
func trackerKey(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return strings.TrimRight(raw, "/")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	return strings.TrimRight(parsed.String(), "/")
}

// hostKey is the tracker's scheme, host and port without its path, so the
// passkey a private tracker puts in the path never reaches a report.
func hostKey(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "invalid"
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}
