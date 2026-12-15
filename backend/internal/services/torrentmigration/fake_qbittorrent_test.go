package torrentmigration

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jfxdev/gardarr/pkg/torrentfile"
)

// testTorrent is a two-file torrent: dir/a.iso (10 bytes) and dir/b.txt (20 bytes)
const testTorrent = "d4:infod5:filesld6:lengthi10e4:pathl5:a.isoeed6:lengthi20e4:pathl5:b.txteee4:name3:dir12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaaee"

// otherTorrent has a different info-hash
const otherTorrent = "d4:infod6:lengthi1e4:name5:x.iso12:piece lengthi16384e6:pieces20:bbbbbbbbbbbbbbbbbbbbee"

func testHash() string {
	hash, err := torrentfile.InfoHash([]byte(testTorrent))
	if err != nil {
		panic(err)
	}
	return hash
}

// fakeTorrent is one torrent held by a fake qBittorrent
type fakeTorrent struct {
	Hash         string
	Name         string
	State        string
	Category     string
	Tags         []string
	SavePath     string
	AutoTMM      bool
	RatioLimit   float64
	SeedingLimit int64
	UpLimit      int64
	SuperSeeding bool
	Files        []qbtFile
	// Completed is how many wanted bytes are on disk and verified
	Completed int64
	// OnDisk is what a recheck finds, including data that was there before
	OnDisk int64
	// checksLeft counts the info reads a recheck stays in the checking state
	checksLeft int
	wasStopped bool
}

func (t *fakeTorrent) wanted() int64 {
	var total int64
	for _, f := range t.Files {
		if f.Priority > 0 {
			total += f.Size
		}
	}
	return total
}

func (t *fakeTorrent) total() int64 {
	var total int64
	for _, f := range t.Files {
		total += f.Size
	}
	return total
}

// fakeQBittorrent simulates the Web API calls the migration uses. Downloads
// advance by Step bytes on every info read while the torrent runs.
type fakeQBittorrent struct {
	*httptest.Server
	mu       sync.Mutex
	torrents map[string]*fakeTorrent
	calls    []string
	forms    map[string][]map[string]string

	// Step is how many bytes a running download gains per info read; 0 stalls
	Step int64
	// CorruptRechecks is how many verifying rechecks lose the last byte
	CorruptRechecks int
	// NoExport answers 404 to /torrents/export
	NoExport bool
	// ExportData overrides the exported .torrent
	ExportData string
	// FailInfo makes /torrents/info answer 500
	FailInfo bool
	// HiddenAfterAdd hides an added torrent from this many info reads
	HiddenAfterAdd int
	// diskData is what the save path already holds for a hash before any add
	diskData map[string]int64
}

func newFakeQBittorrent(t *testing.T) *fakeQBittorrent {
	t.Helper()
	f := &fakeQBittorrent{torrents: map[string]*fakeTorrent{}, forms: map[string][]map[string]string{}, diskData: map[string]int64{}, Step: 10}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// seed adds a complete, seeding copy of testTorrent
func (f *fakeQBittorrent) seed() *fakeTorrent {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeTorrent{
		Hash: testHash(), Name: "My Torrent", State: "uploading", Category: "games", Tags: []string{"keep", "yellow"},
		SavePath: "/data/games", RatioLimit: 2, SeedingLimit: 1440, UpLimit: 5000, SuperSeeding: true,
		Files: []qbtFile{
			{Index: 0, Name: "dir/a renamed.iso", Size: 10, Priority: 1, Progress: 1},
			{Index: 1, Name: "dir/b.txt", Size: 20, Priority: 0, Progress: 0},
		},
		Completed: 10, OnDisk: 10,
	}
	f.torrents[t.Hash] = t
	return t
}

func (f *fakeQBittorrent) get(hash string) *fakeTorrent {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := f.torrents[hash]; t != nil {
		copied := *t
		copied.Files = slices.Clone(t.Files)
		return &copied
	}
	return nil
}

func (f *fakeQBittorrent) update(hash string, change func(*fakeTorrent)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.torrents[hash])
}

func (f *fakeQBittorrent) set(change func(*fakeQBittorrent)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakeQBittorrent) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if call == path {
			n++
		}
	}
	return n
}

func (f *fakeQBittorrent) formsOf(path string) []map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.forms[path])
}

func (f *fakeQBittorrent) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	f.calls = append(f.calls, path)

	if path == "/api/v2/auth/login" {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "fake", Path: "/", HttpOnly: true, Secure: true})
		_, _ = io.WriteString(w, "Ok.")
		return
	}
	if r.Method == http.MethodPost {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			_ = r.ParseMultipartForm(1 << 20)
		} else {
			_ = r.ParseForm()
		}
		form := map[string]string{}
		for key, values := range r.PostForm {
			form[key] = values[len(values)-1]
		}
		if r.MultipartForm != nil {
			for key, values := range r.MultipartForm.Value {
				form[key] = values[len(values)-1]
			}
		}
		f.forms[path] = append(f.forms[path], form)
	}

	hash := strings.ToLower(r.FormValue("hashes"))
	if hash == "" {
		hash = strings.ToLower(r.FormValue("hash"))
	}
	t := f.torrents[hash]

	switch path {
	case "/api/v2/torrents/info":
		if f.FailInfo {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		list := []map[string]any{}
		if t != nil && f.HiddenAfterAdd > 0 {
			f.HiddenAfterAdd--
		} else if t != nil {
			f.tick(t)
			list = append(list, f.info(t))
		}
		_ = json.NewEncoder(w).Encode(list)
	case "/api/v2/torrents/files":
		if t == nil {
			http.NotFound(w, r)
			return
		}
		files := slices.Clone(t.Files)
		left := t.Completed
		for i := range files {
			files[i].Progress = 0
			if files[i].Priority > 0 && files[i].Size > 0 {
				got := min(left, files[i].Size)
				files[i].Progress = float64(got) / float64(files[i].Size)
				left -= got
			}
		}
		_ = json.NewEncoder(w).Encode(files)
	case "/api/v2/app/preferences":
		_, _ = io.WriteString(w, `{"refresh_interval":1}`)
	case "/api/v2/sync/maindata":
		_, _ = io.WriteString(w, `{"server_state":{"free_space_on_disk":1000000}}`)
	case "/api/v2/torrents/export":
		if f.NoExport || t == nil {
			http.NotFound(w, r)
			return
		}
		data := testTorrent
		if f.ExportData != "" {
			data = f.ExportData
		}
		_, _ = io.WriteString(w, data)
	case "/api/v2/torrents/add":
		f.add(w, r)
	case "/api/v2/torrents/start":
		if t != nil {
			t.State = "downloading"
			t.wasStopped = false
		}
	case "/api/v2/torrents/stop":
		if t != nil {
			t.State = "stoppedDL"
			if t.Completed >= t.wanted() {
				t.State = "stoppedUP"
			}
		}
	case "/api/v2/torrents/recheck":
		if t != nil {
			t.wasStopped = strings.HasPrefix(t.State, "stopped")
			t.State = "checkingDL"
			t.checksLeft = 1
		}
	case "/api/v2/torrents/delete":
		delete(f.torrents, hash)
	case "/api/v2/torrents/filePrio":
		for _, id := range strings.Split(r.FormValue("id"), "|") {
			index, _ := strconv.Atoi(id)
			priority, _ := strconv.Atoi(r.FormValue("priority"))
			t.Files[index].Priority = priority
		}
	case "/api/v2/torrents/renameFile":
		for i := range t.Files {
			if t.Files[i].Name == r.FormValue("oldPath") {
				t.Files[i].Name = r.FormValue("newPath")
			}
		}
	case "/api/v2/torrents/setShareLimits":
		t.RatioLimit, _ = strconv.ParseFloat(r.FormValue("ratioLimit"), 64)
		t.SeedingLimit, _ = strconv.ParseInt(r.FormValue("seedingTimeLimit"), 10, 64)
	case "/api/v2/torrents/setSuperSeeding":
		t.SuperSeeding = r.FormValue("value") == "true"
	case "/api/v2/torrents/addTags":
		for _, tag := range strings.Split(r.FormValue("tags"), ",") {
			if !slices.Contains(t.Tags, tag) {
				t.Tags = append(t.Tags, tag)
			}
		}
	case "/api/v2/torrents/createCategory":
	case "/api/v2/torrents/setCategory":
		t.Category = r.FormValue("category")
	case "/api/v2/torrents/rename":
		t.Name = r.FormValue("name")
	case "/api/v2/torrents/addPeers":
	default:
		http.NotFound(w, r)
		return
	}
}

// add takes the uploaded .torrent like qBittorrent: stopped, with the
// original file names, keeping whatever the save path already holds
func (f *fakeQBittorrent) add(w http.ResponseWriter, r *http.Request) {
	file, _, err := r.FormFile("torrents")
	if err != nil {
		http.Error(w, "no torrent", http.StatusBadRequest)
		return
	}
	data, _ := io.ReadAll(file)
	hash, err := torrentfile.InfoHash(data)
	if err != nil {
		http.Error(w, "bad torrent", http.StatusUnsupportedMediaType)
		return
	}
	ratio, _ := strconv.ParseFloat(r.FormValue("ratioLimit"), 64)
	t := &fakeTorrent{
		Hash: hash, Name: r.FormValue("rename"), State: "stoppedDL", Category: r.FormValue("category"),
		SavePath: r.FormValue("savepath"), RatioLimit: ratio,
		Files: []qbtFile{
			{Index: 0, Name: "dir/a.iso", Size: 10, Priority: 1},
			{Index: 1, Name: "dir/b.txt", Size: 20, Priority: 1},
		},
	}
	if existing := f.torrents[hash]; existing != nil {
		// qBittorrent ignores adding a torrent it already has
		return
	}
	if tags := r.FormValue("tags"); tags != "" {
		t.Tags = strings.Split(tags, ",")
	}
	if disk, ok := f.diskData[hash]; ok {
		t.OnDisk = disk
	}
	f.torrents[hash] = t
}

// tick advances checks and downloads on every info read
func (f *fakeQBittorrent) tick(t *fakeTorrent) {
	justChecked := false
	if strings.HasPrefix(t.State, "checking") {
		if t.checksLeft > 0 {
			t.checksLeft--
			return
		}
		t.Completed = min(t.OnDisk, t.wanted())
		if f.CorruptRechecks > 0 && t.Completed == t.wanted() && t.wanted() > 0 && !t.wasStopped {
			f.CorruptRechecks--
			t.Completed--
			t.OnDisk--
		}
		t.State = "downloading"
		if t.wasStopped {
			t.State = "stoppedDL"
		}
		justChecked = true
	}
	if !justChecked && (t.State == "downloading" || t.State == "stalledDL") {
		if f.Step == 0 {
			t.State = "stalledDL"
		} else {
			t.State = "downloading"
			t.Completed = min(t.Completed+f.Step, t.wanted())
			t.OnDisk = max(t.OnDisk, t.Completed)
		}
	}
	if t.Completed >= t.wanted() {
		switch t.State {
		case "downloading", "stalledDL":
			t.State = "uploading"
		case "stoppedDL":
			t.State = "stoppedUP"
		}
	}
}

func (f *fakeQBittorrent) info(t *fakeTorrent) map[string]any {
	progress := 1.0
	if t.wanted() > 0 {
		progress = float64(t.Completed) / float64(t.wanted())
	}
	return map[string]any{
		"hash": t.Hash, "infohash_v1": t.Hash, "name": t.Name, "state": t.State, "progress": progress,
		"size": t.wanted(), "total_size": t.total(), "amount_left": t.wanted() - t.Completed, "completed": t.Completed,
		"save_path": t.SavePath, "category": t.Category, "tags": strings.Join(t.Tags, ", "), "auto_tmm": t.AutoTMM,
		"super_seeding": t.SuperSeeding, "up_limit": t.UpLimit, "dl_limit": 0, "ratio_limit": t.RatioLimit,
		"seeding_time_limit": t.SeedingLimit, "dlspeed": 100, "eta": 3, "num_seeds": 1,
	}
}
