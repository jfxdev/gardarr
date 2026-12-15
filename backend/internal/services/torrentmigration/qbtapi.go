package torrentmigration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jfxdev/gardarr/internal/entities"
)

// maxExportBytes bounds the .torrent a source may hand back; real metainfo is
// far smaller, and the cap keeps a misbehaving server from exhausting memory
const maxExportBytes = 32 << 20

// errNotFound means qBittorrent answered 404: an unknown torrent, or an
// endpoint the instance's Web API version does not have
var errNotFound = errors.New("not found")

// apiClient speaks the qBittorrent Web API calls the migration needs. The
// shared go-qbt client does not offer torrent export, peer injection, file
// renames or the full set of add options, so the migration keeps its own small
// session per worker instead of widening that dependency.
type apiClient struct {
	baseURL  string
	username string
	password string
	http     *http.Client

	mu       sync.Mutex
	loggedIn bool
}

// statusError is an unexpected HTTP status from qBittorrent
type statusError struct {
	call   string
	status int
	body   string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("%s: status %d: %s", e.call, e.status, e.body)
}

func hasStatus(err error, status int) bool {
	var serr *statusError
	return errors.As(err, &serr) && serr.status == status
}

func newAPIClient(conn *entities.WorkerConnection) (*apiClient, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	timeout := conn.RequestTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &apiClient{
		baseURL:  strings.TrimRight(conn.URL, "/"),
		username: conn.Username,
		password: conn.Password,
		http:     &http.Client{Jar: jar, Timeout: timeout},
	}, nil
}

// qbtTorrent is the subset of /torrents/info the migration reads
type qbtTorrent struct {
	Hash                     string  `json:"hash"`
	InfoHashV1               string  `json:"infohash_v1"`
	InfoHashV2               string  `json:"infohash_v2"`
	Name                     string  `json:"name"`
	State                    string  `json:"state"`
	Progress                 float64 `json:"progress"`
	Size                     int64   `json:"size"`
	TotalSize                int64   `json:"total_size"`
	AmountLeft               int64   `json:"amount_left"`
	Completed                int64   `json:"completed"`
	SavePath                 string  `json:"save_path"`
	Category                 string  `json:"category"`
	Tags                     string  `json:"tags"`
	AutoTMM                  bool    `json:"auto_tmm"`
	SeqDL                    bool    `json:"seq_dl"`
	FirstLastPiecePrio       bool    `json:"f_l_piece_prio"`
	SuperSeeding             bool    `json:"super_seeding"`
	UpLimit                  int64   `json:"up_limit"`
	DlLimit                  int64   `json:"dl_limit"`
	RatioLimit               float64 `json:"ratio_limit"`
	SeedingTimeLimit         int64   `json:"seeding_time_limit"`
	InactiveSeedingTimeLimit *int64  `json:"inactive_seeding_time_limit"`
	DlSpeed                  int64   `json:"dlspeed"`
	ETA                      int64   `json:"eta"`
	NumSeeds                 int     `json:"num_seeds"`
	NumComplete              int     `json:"num_complete"`
	// "private" in 5.1, "isPrivate" in the 5.0 documentation
	Private   *bool `json:"private"`
	IsPrivate *bool `json:"isPrivate"`
}

type qbtFile struct {
	Index    int     `json:"index"`
	Name     string  `json:"name"`
	Size     int64   `json:"size"`
	Progress float64 `json:"progress"`
	Priority int     `json:"priority"`
}

func (c *apiClient) login(ctx context.Context) error {
	form := url.Values{"username": {c.username}, "password": {c.password}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// qBittorrent's CSRF check wants Referer to match the Host it was called on
	req.Header.Set("Referer", c.baseURL)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("qBittorrent login: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	// Before 5.2 a failed login still answers 200 with "Fails."
	if (resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent) || strings.TrimSpace(string(body)) == "Fails." {
		return fmt.Errorf("qBittorrent login failed (status %d)", resp.StatusCode)
	}
	c.mu.Lock()
	c.loggedIn = true
	c.mu.Unlock()
	return nil
}

// do sends one request, logging in first and once more when the session has
// expired. body is rebuilt per attempt by makeBody.
func (c *apiClient) do(ctx context.Context, method, path string, query url.Values, makeBody func() (io.Reader, string, error)) (*http.Response, error) {
	for attempt := 0; attempt < 2; attempt++ {
		c.mu.Lock()
		loggedIn := c.loggedIn
		c.mu.Unlock()
		if !loggedIn {
			if err := c.login(ctx); err != nil {
				return nil, err
			}
		}

		var (
			body        io.Reader
			contentType string
		)
		if makeBody != nil {
			var err error
			if body, contentType, err = makeBody(); err != nil {
				return nil, err
			}
		}
		endpoint := c.baseURL + path
		if len(query) > 0 {
			endpoint += "?" + query.Encode()
		}
		req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
		if err != nil {
			return nil, err
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		req.Header.Set("Referer", c.baseURL)
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", method, path, err)
		}
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
			_ = resp.Body.Close()
			c.mu.Lock()
			c.loggedIn = false
			c.mu.Unlock()
			continue
		}
		if resp.StatusCode == http.StatusNotFound {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("%s %s: %w", method, path, errNotFound)
		}
		if resp.StatusCode >= 300 {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			_ = resp.Body.Close()
			return nil, &statusError{call: method + " " + path, status: resp.StatusCode, body: strings.TrimSpace(string(msg))}
		}
		return resp, nil
	}
	return nil, fmt.Errorf("%s %s: qBittorrent rejected the session", method, path)
}

func (c *apiClient) postForm(ctx context.Context, path string, form url.Values) error {
	resp, err := c.do(ctx, http.MethodPost, path, nil, func() (io.Reader, string, error) {
		return strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", nil
	})
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func (c *apiClient) getJSON(ctx context.Context, path string, query url.Values, out any) error {
	resp, err := c.do(ctx, http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

// torrent returns the torrent with hash, or nil when the instance has none
func (c *apiClient) torrent(ctx context.Context, hash string) (*qbtTorrent, error) {
	var list []qbtTorrent
	if err := c.getJSON(ctx, "/api/v2/torrents/info", url.Values{"hashes": {hash}}, &list); err != nil {
		return nil, err
	}
	for i := range list {
		if matchesHash(&list[i], hash) {
			return &list[i], nil
		}
	}
	return nil, nil
}

func matchesHash(t *qbtTorrent, hash string) bool {
	return strings.EqualFold(t.Hash, hash) || strings.EqualFold(t.InfoHashV1, hash) || strings.EqualFold(t.InfoHashV2, hash)
}

func (c *apiClient) files(ctx context.Context, hash string) ([]qbtFile, error) {
	var files []qbtFile
	if err := c.getJSON(ctx, "/api/v2/torrents/files", url.Values{"hash": {hash}}, &files); err != nil {
		return nil, err
	}
	return files, nil
}

// freeSpace is the free space qBittorrent reports for its default save path
func (c *apiClient) freeSpace(ctx context.Context) (int64, error) {
	var data struct {
		ServerState struct {
			FreeSpaceOnDisk int64 `json:"free_space_on_disk"`
		} `json:"server_state"`
	}
	if err := c.getJSON(ctx, "/api/v2/sync/maindata", nil, &data); err != nil {
		return 0, err
	}
	return data.ServerState.FreeSpaceOnDisk, nil
}

// export downloads the torrent's .torrent file (qBittorrent 4.5+)
func (c *apiClient) export(ctx context.Context, hash string) ([]byte, error) {
	resp, err := c.do(ctx, http.MethodGet, "/api/v2/torrents/export", url.Values{"hash": {hash}}, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxExportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxExportBytes {
		return nil, errors.New("exported torrent is too large")
	}
	return data, nil
}

// addOptions are the /torrents/add fields the migration sets
type addOptions struct {
	TorrentFile              []byte
	SavePath                 string
	Category                 string
	Tags                     []string
	Rename                   string
	AutoTMM                  *bool
	RatioLimit               float64
	SeedingTimeLimit         int64
	InactiveSeedingTimeLimit *int64
	UpLimit                  int64
	DlLimit                  int64
	SequentialDownload       bool
	FirstLastPiecePrio       bool
	ContentLayout            string
}

// add adds a torrent in the stopped state, so the migration can configure and
// inspect it before any byte is written
func (c *apiClient) add(ctx context.Context, opts addOptions) error {
	fields := map[string]string{
		// "stopped" since 5.0, "paused" before; each version ignores the other
		"stopped":            "true",
		"paused":             "true",
		"category":           opts.Category,
		"tags":               strings.Join(opts.Tags, ","),
		"rename":             opts.Rename,
		"ratioLimit":         strconv.FormatFloat(opts.RatioLimit, 'f', -1, 64),
		"seedingTimeLimit":   strconv.FormatInt(opts.SeedingTimeLimit, 10),
		"sequentialDownload": strconv.FormatBool(opts.SequentialDownload),
		"firstLastPiecePrio": strconv.FormatBool(opts.FirstLastPiecePrio),
	}
	if opts.SavePath != "" {
		fields["savepath"] = opts.SavePath
	}
	if opts.ContentLayout != "" {
		fields["contentLayout"] = opts.ContentLayout
	}
	// qBittorrent reports an unlimited torrent as 0 or -1; leave those unset
	if opts.UpLimit > 0 {
		fields["upLimit"] = strconv.FormatInt(opts.UpLimit, 10)
	}
	if opts.DlLimit > 0 {
		fields["dlLimit"] = strconv.FormatInt(opts.DlLimit, 10)
	}
	if opts.AutoTMM != nil {
		fields["autoTMM"] = strconv.FormatBool(*opts.AutoTMM)
	}
	if opts.InactiveSeedingTimeLimit != nil {
		fields["inactiveSeedingTimeLimit"] = strconv.FormatInt(*opts.InactiveSeedingTimeLimit, 10)
	}

	resp, err := c.do(ctx, http.MethodPost, "/api/v2/torrents/add", nil, func() (io.Reader, string, error) {
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		part, err := writer.CreateFormFile("torrents", "migration.torrent")
		if err != nil {
			return nil, "", err
		}
		if _, err := part.Write(opts.TorrentFile); err != nil {
			return nil, "", err
		}
		for key, value := range fields {
			if err := writer.WriteField(key, value); err != nil {
				return nil, "", err
			}
		}
		if err := writer.Close(); err != nil {
			return nil, "", err
		}
		return &buf, writer.FormDataContentType(), nil
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if strings.TrimSpace(string(body)) == "Fails." {
		return errors.New("qBittorrent refused to add the torrent")
	}
	return nil
}

func (c *apiClient) hashesAction(ctx context.Context, action, hash string, extra url.Values) error {
	form := url.Values{"hashes": {hash}}
	for key, values := range extra {
		form[key] = values
	}
	return c.postForm(ctx, "/api/v2/torrents/"+action, form)
}

// start and stop use the 5.0 endpoint names and fall back to the 4.x ones
func (c *apiClient) start(ctx context.Context, hash string) error {
	err := c.hashesAction(ctx, "start", hash, nil)
	if errors.Is(err, errNotFound) {
		return c.hashesAction(ctx, "resume", hash, nil)
	}
	return err
}

func (c *apiClient) stop(ctx context.Context, hash string) error {
	err := c.hashesAction(ctx, "stop", hash, nil)
	if errors.Is(err, errNotFound) {
		return c.hashesAction(ctx, "pause", hash, nil)
	}
	return err
}

func (c *apiClient) recheck(ctx context.Context, hash string) error {
	return c.hashesAction(ctx, "recheck", hash, nil)
}

func (c *apiClient) remove(ctx context.Context, hash string, deleteFiles bool) error {
	return c.hashesAction(ctx, "delete", hash, url.Values{"deleteFiles": {strconv.FormatBool(deleteFiles)}})
}

func (c *apiClient) addPeers(ctx context.Context, hash string, peers []string) error {
	return c.postForm(ctx, "/api/v2/torrents/addPeers", url.Values{"hashes": {hash}, "peers": {strings.Join(peers, "|")}})
}

func (c *apiClient) setShareLimits(ctx context.Context, hash string, ratio float64, seedingTime int64, inactiveSeedingTime *int64) error {
	form := url.Values{
		"hashes":           {hash},
		"ratioLimit":       {strconv.FormatFloat(ratio, 'f', -1, 64)},
		"seedingTimeLimit": {strconv.FormatInt(seedingTime, 10)},
	}
	inactive := int64(-2)
	if inactiveSeedingTime != nil {
		inactive = *inactiveSeedingTime
	}
	form.Set("inactiveSeedingTimeLimit", strconv.FormatInt(inactive, 10))
	return c.postForm(ctx, "/api/v2/torrents/setShareLimits", form)
}

func (c *apiClient) setSuperSeeding(ctx context.Context, hash string, enabled bool) error {
	return c.hashesAction(ctx, "setSuperSeeding", hash, url.Values{"value": {strconv.FormatBool(enabled)}})
}

func (c *apiClient) setFilePriority(ctx context.Context, hash string, indexes []int, priority int) error {
	ids := make([]string, len(indexes))
	for i, index := range indexes {
		ids[i] = strconv.Itoa(index)
	}
	return c.postForm(ctx, "/api/v2/torrents/filePrio", url.Values{
		"hash": {hash}, "id": {strings.Join(ids, "|")}, "priority": {strconv.Itoa(priority)},
	})
}

func (c *apiClient) renameFile(ctx context.Context, hash, oldPath, newPath string) error {
	return c.postForm(ctx, "/api/v2/torrents/renameFile", url.Values{
		"hash": {hash}, "oldPath": {oldPath}, "newPath": {newPath},
	})
}

func (c *apiClient) addTags(ctx context.Context, hash string, tags []string) error {
	return c.hashesAction(ctx, "addTags", hash, url.Values{"tags": {strings.Join(tags, ",")}})
}

// setCategory creates the category when the instance lacks it, then assigns it
func (c *apiClient) setCategory(ctx context.Context, hash, category string) error {
	if category != "" {
		// 409 means it already exists, which is what we want
		if err := c.postForm(ctx, "/api/v2/torrents/createCategory", url.Values{"category": {category}}); err != nil && !hasStatus(err, http.StatusConflict) {
			return err
		}
	}
	return c.hashesAction(ctx, "setCategory", hash, url.Values{"category": {category}})
}

func (c *apiClient) rename(ctx context.Context, hash, name string) error {
	return c.postForm(ctx, "/api/v2/torrents/rename", url.Values{"hash": {hash}, "name": {name}})
}

// refreshInterval is how often qBittorrent refreshes the torrent states its
// Web API serves (Advanced > Refresh interval, 1500 ms by default)
func (c *apiClient) refreshInterval(ctx context.Context) time.Duration {
	var prefs struct {
		RefreshInterval *int `json:"refresh_interval"`
	}
	if err := c.getJSON(ctx, "/api/v2/app/preferences", nil, &prefs); err != nil || prefs.RefreshInterval == nil || *prefs.RefreshInterval <= 0 {
		return 1500 * time.Millisecond
	}
	return min(time.Duration(*prefs.RefreshInterval)*time.Millisecond, 30*time.Second)
}
