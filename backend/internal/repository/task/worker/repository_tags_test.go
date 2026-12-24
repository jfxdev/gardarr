package task

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/pkg/errors"
	"github.com/jfxdev/go-qbt"
)

const tagsTestHash = "46625f923fe7f4db27d2fe010ebe8c39bcfad3e2"

// fakeTagServer is a qBittorrent Web API holding one torrent whose tags
// change the way qBittorrent changes them.
type fakeTagServer struct {
	mu sync.Mutex
	// tags as qBittorrent reports them ("a, b")
	tags string
	// hidden is how many torrents/info calls still miss the torrent, like a
	// magnet qBittorrent has not finished adding
	hidden int
	// ignoreTags makes addTags and removeTags answer Ok without a change
	ignoreTags bool
	added      bool
	// tagFields holds the "tags" form values of every addTags/removeTags call
	tagFields [][]string
}

func (f *fakeTagServer) client(t *testing.T) *qbt.Client {
	t.Helper()
	return newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		switch r.URL.Path {
		case "/api/v2/torrents/add":
			f.added = true
		case "/api/v2/torrents/info":
			listed := []map[string]any{}
			if f.hidden > 0 {
				f.hidden--
			} else {
				listed = append(listed, map[string]any{
					"hash": tagsTestHash, "infohash_v1": tagsTestHash, "name": "Castlevania",
					"magnet_uri": "magnet:?xt=urn:btih:" + tagsTestHash, "tags": f.tags,
				})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(listed)
		case "/api/v2/torrents/addTags", "/api/v2/torrents/removeTags":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			fields := r.PostForm["tags"]
			f.tagFields = append(f.tagFields, fields)
			if !f.ignoreTags && len(fields) > 0 {
				// qBittorrent reads one field (the last of a repeated one) and
				// splits it on commas
				f.tags = applyTags(f.tags, strings.Split(fields[len(fields)-1], ","), strings.HasSuffix(r.URL.Path, "/addTags"))
			}
		}
		_, _ = w.Write([]byte("Ok."))
	})
}

func applyTags(current string, tags []string, add bool) string {
	result := splitTaskTags(current)
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		kept := result[:0]
		for _, existing := range result {
			if existing != tag {
				kept = append(kept, existing)
			}
		}
		result = kept
		if add {
			result = append(result, tag)
		}
	}
	return strings.Join(result, ", ")
}

// fastAddLookup shortens the wait for a newly added torrent.
func fastAddLookup(t *testing.T, attempts int) {
	t.Helper()
	previousAttempts, previousInterval := addLookupAttempts, addLookupInterval
	addLookupAttempts, addLookupInterval = attempts, time.Millisecond
	t.Cleanup(func() { addLookupAttempts, addLookupInterval = previousAttempts, previousInterval })
}

func TestRepositoryAddTags(t *testing.T) {
	magnet := "magnet:?xt=urn:btih:" + tagsTestHash + "&dn=Castlevania"
	requested := []string{"game", "pc", "version::1.1.5"}

	tests := []struct {
		name       string
		server     *fakeTagServer
		tags       []string
		wantTags   []string
		wantFields [][]string
		wantErr    string
		wantAdded  bool
	}{
		{
			name:       "every tag is sent in one comma-separated field",
			tags:       requested,
			wantTags:   requested,
			wantFields: [][]string{{"game,pc,version::1.1.5"}},
			wantAdded:  true,
		},
		{
			name:       "waits for a magnet qBittorrent is still adding",
			server:     &fakeTagServer{hidden: 3},
			tags:       requested,
			wantTags:   requested,
			wantFields: [][]string{{"game,pc,version::1.1.5"}},
			wantAdded:  true,
		},
		{
			name:      "no tags leaves the torrent untouched",
			wantTags:  []string{},
			wantAdded: true,
		},
		{
			name:       "fails when qBittorrent does not apply the tags",
			server:     &fakeTagServer{ignoreTags: true},
			tags:       requested,
			wantFields: [][]string{{"game,pc,version::1.1.5"}},
			wantErr:    "did not apply the tags [game pc version::1.1.5]",
			wantAdded:  true,
		},
		{
			name:      "fails when the torrent never shows up",
			server:    &fakeTagServer{hidden: 100},
			tags:      requested,
			wantErr:   "failed to retrieve created task",
			wantAdded: true,
		},
		{
			name:    "a tag with a comma is rejected before adding",
			tags:    []string{"game", "a,b"},
			wantErr: "must not contain a comma",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fastAddLookup(t, 5)
			server := tt.server
			if server == nil {
				server = &fakeTagServer{}
			}
			repo := New(server.client(t))

			task, err := repo.Add(schemas.TaskCreateSchema{MagnetURI: magnet, Category: "Games", Tags: tt.tags})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Add() error = %v, want %q", err, tt.wantErr)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(task.Tags, tt.wantTags) {
					t.Errorf("Tags = %#v, want %#v", task.Tags, tt.wantTags)
				}
			}
			if server.added != tt.wantAdded {
				t.Errorf("torrent added = %v, want %v", server.added, tt.wantAdded)
			}
			if !reflect.DeepEqual(server.tagFields, tt.wantFields) {
				t.Errorf("tag fields = %#v, want %#v", server.tagFields, tt.wantFields)
			}
		})
	}
}

func TestRepositoryAddFileTags(t *testing.T) {
	fastAddLookup(t, 5)
	server := &fakeTagServer{hidden: 1}
	repo := New(server.client(t))

	task, err := repo.AddFile("a.torrent", []byte("data"), []string{tagsTestHash}, schemas.TaskCreateFromFileSchema{Tags: []string{"game", "pc"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"game", "pc"}; !reflect.DeepEqual(task.Tags, want) {
		t.Errorf("Tags = %#v, want %#v", task.Tags, want)
	}

	if _, err := repo.AddFile("a.torrent", []byte("data"), []string{tagsTestHash}, schemas.TaskCreateFromFileSchema{Tags: []string{"a,b"}}); !errors.Is(err, errors.ErrInvalidInput) {
		t.Errorf("comma tag error = %v, want ErrInvalidInput", err)
	}
}

func TestRepositorySetTags(t *testing.T) {
	tests := []struct {
		name       string
		server     *fakeTagServer
		hash       string
		tags       []string
		wantTags   []string
		wantFields [][]string
		wantErr    string
		wantErrIs  error
	}{
		{
			name:       "adds every missing tag at once",
			server:     &fakeTagServer{tags: "version::1.1.5"},
			tags:       []string{"game", "pc", "version::1.1.5"},
			wantTags:   []string{"version::1.1.5", "game", "pc"},
			wantFields: [][]string{{"game,pc"}},
		},
		{
			name:       "removes every extra tag at once",
			server:     &fakeTagServer{tags: "iso, linux, keep"},
			tags:       []string{"iso"},
			wantTags:   []string{"iso"},
			wantFields: [][]string{{"linux,keep"}},
		},
		{
			name:     "an unchanged tag set writes nothing",
			server:   &fakeTagServer{tags: "game, pc"},
			tags:     []string{"pc", "game"},
			wantTags: []string{"game", "pc"},
		},
		{
			name:       "fails when qBittorrent does not apply the change",
			server:     &fakeTagServer{tags: "version::1.1.5", ignoreTags: true},
			tags:       []string{"game", "version::1.1.5"},
			wantFields: [][]string{{"game"}, {"game"}},
			wantErr:    "did not apply the tags: missing [game]",
		},
		{
			name:      "a tag with a comma is rejected before any change",
			server:    &fakeTagServer{tags: "iso"},
			tags:      []string{"a,b"},
			wantErrIs: errors.ErrInvalidInput,
		},
		{
			name:      "unknown torrent",
			hash:      "0000000000000000000000000000000000000000",
			tags:      []string{"game"},
			wantErrIs: errors.ErrTaskNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := tt.server
			if server == nil {
				server = &fakeTagServer{}
			}
			hash := tt.hash
			if hash == "" {
				hash = tagsTestHash
			}

			tags, err := New(server.client(t)).SetTags(hash, tt.tags)
			switch {
			case tt.wantErrIs != nil:
				if !errors.Is(err, tt.wantErrIs) {
					t.Fatalf("SetTags() error = %v, want %v", err, tt.wantErrIs)
				}
			case tt.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("SetTags() error = %v, want %q", err, tt.wantErr)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(tags, tt.wantTags) {
					t.Errorf("tags = %#v, want %#v", tags, tt.wantTags)
				}
			}
			if !reflect.DeepEqual(server.tagFields, tt.wantFields) {
				t.Errorf("tag fields = %#v, want %#v", server.tagFields, tt.wantFields)
			}
		})
	}
}

func TestRepositoryAddTagsSendsOneField(t *testing.T) {
	server := &fakeTagServer{tags: "linux"}

	if err := New(server.client(t)).AddTags(tagsTestHash, []string{"game", "pc"}); err != nil {
		t.Fatal(err)
	}
	if want := "linux, game, pc"; server.tags != want {
		t.Errorf("tags = %q, want %q", server.tags, want)
	}
	if err := New(server.client(t)).AddTags(tagsTestHash, []string{"a,b"}); !errors.Is(err, errors.ErrInvalidInput) {
		t.Errorf("comma tag error = %v, want ErrInvalidInput", err)
	}
}

func TestMagnetDisplayNameIsDecoded(t *testing.T) {
	t.Parallel()

	const dn = "Castlevania%3A+Belmont%26%23039%3Bs+Curse+%26amp%3B+more"
	const want = "Castlevania: Belmont's Curse & more"

	uri, err := ParseMagnetLink("magnet:?xt=urn:btih:" + tagsTestHash + "&dn=" + dn)
	if err != nil {
		t.Fatal(err)
	}
	if uri.DisplayName != want {
		t.Errorf("ParseMagnetLink DisplayName = %q, want %q", uri.DisplayName, want)
	}

	item := &qbt.TorrentResponse{Name: "Castlevania: Belmont&#039;s Curse", MagnetLink: &qbt.MagnetLink{DisplayName: "Castlevania: Belmont&#039;s Curse &amp; more"}}
	if got := toTask(item).MagnetLink.DisplayName; got != want {
		t.Errorf("toTask MagnetLink.DisplayName = %q, want %q", got, want)
	}
}

func TestRepositoryRemoveTagsLeavesTheOthers(t *testing.T) {
	server := &fakeTagServer{tags: "linux, issue:stalled, issue:no_sources"}
	repo := New(server.client(t))

	if err := repo.RemoveTags(tagsTestHash, []string{"issue:stalled", "issue:no_sources"}); err != nil {
		t.Fatal(err)
	}
	if want := "linux"; server.tags != want {
		t.Errorf("tags = %q, want %q", server.tags, want)
	}
	if want := [][]string{{"issue:stalled,issue:no_sources"}}; !reflect.DeepEqual(server.tagFields, want) {
		t.Errorf("tag fields = %#v, want %#v", server.tagFields, want)
	}

	if err := repo.RemoveTags(tagsTestHash, nil); err != nil {
		t.Errorf("no tags: %v", err)
	}
	if len(server.tagFields) != 1 {
		t.Errorf("no tags should not call qBittorrent, got %#v", server.tagFields)
	}
	if err := repo.RemoveTags(tagsTestHash, []string{"a,b"}); !errors.Is(err, errors.ErrInvalidInput) {
		t.Errorf("comma tag error = %v, want ErrInvalidInput", err)
	}
}
