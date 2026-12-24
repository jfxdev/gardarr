package trackers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	trackerrepo "github.com/jfxdev/gardarr/internal/repository/tracker"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	listBody = "# best\nudp://open.example:1337/announce\n\nhttps://secure.example:443/announce\nnot a url\nudp://open.example:1337/announce\n"

	deadHostURL  = "udp://dead.example:6969/announce"
	deadHost     = "udp://dead.example:6969"
	liveURL      = "udp://live.example:6969/announce"
	replacement  = "udp://new.example:6969/announce"
	stalledState = "STALLED_DOWNLOAD"
)

func boolPtr(b bool) *bool { return &b }

type fakeTorrent struct {
	task     *entities.Task
	trackers []*entities.TaskTracker
	listErr  error
}

type fakeWorkers struct {
	mu       sync.Mutex
	workers  []*entities.Worker
	torrents []*fakeTorrent
	errors   map[string]string
	adds     map[string][]string
	removes  map[string][]string
	edits    map[string][]string
}

func newFakeWorkers(workerIDs ...uuid.UUID) *fakeWorkers {
	f := &fakeWorkers{errors: map[string]string{}, adds: map[string][]string{}, removes: map[string][]string{}, edits: map[string][]string{}}
	for _, id := range workerIDs {
		f.workers = append(f.workers, &entities.Worker{UUID: id})
	}
	return f
}

func (f *fakeWorkers) add(workerID uuid.UUID, hash string, private *bool, state string, trackers ...*entities.TaskTracker) *fakeTorrent {
	torrent := &fakeTorrent{
		task: &entities.Task{
			WorkerID: workerID, Hash: hash, ID: hash, Name: "torrent " + hash, State: state,
			Private: private, CreatedAt: time.Now().Add(-48 * time.Hour),
		},
		trackers: trackers,
	}
	f.torrents = append(f.torrents, torrent)
	return torrent
}

func tracker(url string, status int, message string) *entities.TaskTracker {
	return &entities.TaskTracker{URL: url, Status: status, Message: message}
}

func (f *fakeWorkers) ListWorkersBasic() ([]*entities.Worker, error) { return f.workers, nil }

func (f *fakeWorkers) ListTasks(_ context.Context, workers []*entities.Worker) (*entities.TaskListResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	result := &entities.TaskListResult{Errors: map[string]string{}}
	for _, worker := range workers {
		if reason, failed := f.errors[worker.UUID.String()]; failed {
			result.Errors[worker.UUID.String()] = reason
			continue
		}
		for _, torrent := range f.torrents {
			if torrent.task.WorkerID == worker.UUID {
				copied := *torrent.task
				result.Tasks = append(result.Tasks, &copied)
			}
		}
	}
	return result, nil
}

func (f *fakeWorkers) find(workerID, hash string) *fakeTorrent {
	for _, torrent := range f.torrents {
		if torrent.task.WorkerID.String() == workerID && torrent.task.Hash == hash {
			return torrent
		}
	}
	return nil
}

func (f *fakeWorkers) ListWorkerTaskTrackers(_ context.Context, workerID, hash string) ([]*entities.TaskTracker, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	torrent := f.find(workerID, hash)
	if torrent == nil {
		return nil, apierrors.ErrTaskNotFound
	}
	if torrent.listErr != nil {
		return nil, torrent.listErr
	}
	return append([]*entities.TaskTracker{tracker("** [DHT] **", 2, "")}, torrent.trackers...), nil
}

func (f *fakeWorkers) AddWorkerTaskTrackers(_ context.Context, workerID, hash string, urls []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adds[workerID+":"+hash] = append(f.adds[workerID+":"+hash], urls...)
	torrent := f.find(workerID, hash)
	for _, url := range urls {
		torrent.trackers = append(torrent.trackers, tracker(url, 1, ""))
	}
	return nil
}

func (f *fakeWorkers) RemoveWorkerTaskTrackers(_ context.Context, workerID, hash string, urls []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removes[workerID+":"+hash] = append(f.removes[workerID+":"+hash], urls...)
	torrent := f.find(workerID, hash)
	kept := torrent.trackers[:0:0]
	for _, t := range torrent.trackers {
		if !contains(urls, t.URL) {
			kept = append(kept, t)
		}
	}
	torrent.trackers = kept
	return nil
}

func (f *fakeWorkers) EditWorkerTaskTracker(_ context.Context, workerID, hash, origURL, newURL string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.edits[workerID+":"+hash] = append(f.edits[workerID+":"+hash], origURL+" -> "+newURL)
	for _, t := range f.find(workerID, hash).trackers {
		if t.URL == origURL {
			t.URL = newURL
		}
	}
	return nil
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

type harness struct {
	svc     *Service
	workers *fakeWorkers
	worker  uuid.UUID
	list    *httptest.Server
	now     time.Time
	hits    int
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{worker: uuid.New(), now: time.Now()}
	h.workers = newFakeWorkers(h.worker)
	h.list = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		h.hits++
		_, _ = w.Write([]byte(listBody))
	}))
	t.Cleanup(h.list.Close)

	db := database.SetupTestDB(t, &models.TrackerSettings{}, &models.TrackerHostFailure{})
	h.svc = NewService(trackerrepo.NewRepository(db), h.workers, time.Minute)
	h.svc.now = func() time.Time { return h.now }
	h.svc.list.now = h.svc.now

	listURL := h.list.URL
	_, err := h.svc.UpdateSettings(context.Background(), SettingsPatch{ListURL: &listURL})
	require.NoError(t, err)
	return h
}

func (h *harness) ref(hash string) TorrentRef {
	return TorrentRef{WorkerID: h.worker.String(), Hash: hash}
}

func TestParseList(t *testing.T) {
	list, err := parseList(strings.NewReader(listBody))
	require.NoError(t, err)
	assert.Equal(t, []string{"udp://open.example:1337/announce", "https://secure.example:443/announce"}, list)

	_, err = parseList(strings.NewReader("# nothing\nnot a url\nftp://x.example/a\n"))
	assert.ErrorIs(t, err, ErrEmptyList)
}

func TestListFetcherCachesAndFallsBackToStaleCopy(t *testing.T) {
	hits, fail := 0, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		if fail {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(listBody))
	}))
	defer server.Close()

	now := time.Now()
	fetcher := newListFetcher()
	fetcher.now = func() time.Time { return now }

	first, err := fetcher.Get(context.Background(), server.URL)
	require.NoError(t, err)
	_, err = fetcher.Get(context.Background(), server.URL)
	require.NoError(t, err)
	assert.Equal(t, 1, hits, "a fresh copy is not fetched again")

	now = now.Add(listCacheTTL + time.Minute)
	fail = true
	stale, err := fetcher.Get(context.Background(), server.URL)
	require.NoError(t, err)
	assert.Equal(t, first, stale, "an expired copy is served when the refresh fails")
	assert.Equal(t, 2, hits)

	_, err = fetcher.Get(context.Background(), server.URL+"/other")
	assert.ErrorIs(t, err, ErrListUnavailable, "another list has no copy to fall back on")
}

func TestUpdateSettingsChangesOnlySentFieldsAndValidates(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	settings, err := h.svc.UpdateSettings(ctx, SettingsPatch{AutoReinforce: boolPtr(true)})
	require.NoError(t, err)
	assert.True(t, settings.AutoReinforce)
	assert.Equal(t, h.list.URL, settings.ListURL, "the list URL was not sent and stays")
	assert.Equal(t, defaultAutoStalledHours, settings.AutoStalledHours)

	bad := "ftp://x.example/list.txt"
	zero, huge := 0, maxDeadAfterDays+1
	for name, patch := range map[string]SettingsPatch{
		"scheme": {ListURL: &bad},
		"hours":  {AutoStalledHours: &zero},
		"days":   {DeadAfterDays: &huge},
		"mixed":  {AutoReinforce: boolPtr(false), DeadAfterDays: &zero},
	} {
		_, err := h.svc.UpdateSettings(ctx, patch)
		assert.ErrorIs(t, err, apierrors.ErrInvalidInput, name)
	}
	after, err := h.svc.GetSettings(ctx)
	require.NoError(t, err)
	assert.True(t, after.AutoReinforce, "a rejected patch changes nothing")

	empty := " "
	reset, err := h.svc.UpdateSettings(ctx, SettingsPatch{ListURL: &empty})
	require.NoError(t, err)
	assert.Equal(t, DefaultListURL, reset.ListURL)
}

func TestReinforceAddsOnlyMissingTrackersToPublicTorrents(t *testing.T) {
	h := newHarness(t)
	h.workers.add(h.worker, "public", boolPtr(false), stalledState, tracker("udp://OPEN.example:1337/announce", 2, ""))
	h.workers.add(h.worker, "private", boolPtr(true), stalledState)
	h.workers.add(h.worker, "unknown", nil, stalledState)
	h.workers.add(h.worker, "full", boolPtr(false), stalledState,
		tracker("udp://open.example:1337/announce", 2, ""), tracker("https://secure.example:443/announce/", 2, ""))

	refs := []TorrentRef{h.ref("public"), h.ref("private"), h.ref("unknown"), h.ref("full"), h.ref("gone"), h.ref("public")}
	result, err := h.svc.Reinforce(context.Background(), refs, false)
	require.NoError(t, err)

	assert.Equal(t, 5, result.Matched, "the duplicate is reported once")
	assert.Equal(t, map[string]int{StatusApplied: 1, StatusSkipped: 2, StatusUnchanged: 1, StatusNotFound: 1}, result.Counts)
	assert.Equal(t, []string{"https://secure.example:443/announce"}, h.workers.adds[h.worker.String()+":public"])
	assert.Empty(t, h.workers.adds[h.worker.String()+":private"], "a private torrent is never written")
	assert.Empty(t, h.workers.adds[h.worker.String()+":unknown"], "an unknown flag counts as private")

	byHash := map[string]Outcome{}
	for _, outcome := range result.Results {
		byHash[outcome.Hash] = outcome
	}
	assert.Equal(t, ReasonPrivate, byHash["private"].Reason)
	assert.Equal(t, ReasonPrivacyUnknown, byHash["unknown"].Reason)
}

func TestReinforceDryRunWritesNothing(t *testing.T) {
	h := newHarness(t)
	h.workers.add(h.worker, "public", boolPtr(false), stalledState)

	result, err := h.svc.Reinforce(context.Background(), []TorrentRef{h.ref("public")}, true)
	require.NoError(t, err)
	assert.True(t, result.DryRun)
	assert.Equal(t, StatusWouldApply, result.Results[0].Status)
	assert.Len(t, result.Results[0].URLs, 2)
	assert.Empty(t, h.workers.adds)
}

func TestReinforceValidatesBeforeAnySideEffect(t *testing.T) {
	h := newHarness(t)
	h.workers.add(h.worker, "public", boolPtr(false), stalledState)
	ctx := context.Background()

	_, err := h.svc.Reinforce(ctx, nil, false)
	assert.ErrorIs(t, err, apierrors.ErrInvalidInput)
	_, err = h.svc.Reinforce(ctx, []TorrentRef{h.ref("public"), {WorkerID: "nope", Hash: "x"}}, false)
	assert.ErrorIs(t, err, apierrors.ErrInvalidUUID)
	_, err = h.svc.Reinforce(ctx, []TorrentRef{h.ref("all")}, false)
	assert.ErrorIs(t, err, apierrors.ErrInvalidInput)
	_, err = h.svc.Reinforce(ctx, []TorrentRef{{WorkerID: uuid.NewString(), Hash: "x"}}, false)
	assert.ErrorIs(t, err, apierrors.ErrWorkerNotFound)
	assert.Empty(t, h.workers.adds)

	tooMany := make([]TorrentRef, MaxBatchTorrents+1)
	for i := range tooMany {
		tooMany[i] = h.ref(fmt.Sprintf("h%d", i))
	}
	_, err = h.svc.Reinforce(ctx, tooMany, false)
	assert.ErrorIs(t, err, apierrors.ErrInvalidInput)

	// An unreachable list fails the call before anything is written
	h.list.Close()
	h.svc.list = newListFetcher()
	_, err = h.svc.Reinforce(ctx, []TorrentRef{h.ref("public")}, false)
	assert.ErrorIs(t, err, ErrListUnavailable)
	assert.Empty(t, h.workers.adds)
}

func TestReinforceReportsAWorkerThatCannotBeRead(t *testing.T) {
	h := newHarness(t)
	h.workers.add(h.worker, "public", boolPtr(false), stalledState)
	h.workers.errors[h.worker.String()] = "unreachable"

	result, err := h.svc.Reinforce(context.Background(), []TorrentRef{h.ref("public")}, false)
	require.NoError(t, err)
	assert.Equal(t, StatusFailed, result.Results[0].Status)
	assert.Equal(t, "unreachable", result.Results[0].Reason)
	assert.Equal(t, "unreachable", result.WorkerErrors[h.worker.String()])
}

func TestReinforceStalledSelectsStalledPublicDownloads(t *testing.T) {
	h := newHarness(t)
	h.workers.add(h.worker, "stalled", boolPtr(false), stalledState)
	h.workers.add(h.worker, "private", boolPtr(true), stalledState)
	h.workers.add(h.worker, "downloading", boolPtr(false), "DOWNLOADING")
	fresh := h.workers.add(h.worker, "fresh", boolPtr(false), stalledState)
	fresh.task.CreatedAt = h.now.Add(-time.Hour)
	recent := h.workers.add(h.worker, "recent", boolPtr(false), stalledState)
	activity := h.now.Add(-time.Hour)
	recent.task.LastActivity = &activity

	result, err := h.svc.ReinforceStalled(context.Background(), nil, 6, false)
	require.NoError(t, err)
	assert.Equal(t, 1, result.Matched)
	assert.Equal(t, 1, result.SkippedPrivate)
	assert.Equal(t, "stalled", result.Results[0].Hash)
	assert.Len(t, h.workers.adds, 1)

	_, err = h.svc.ReinforceStalled(context.Background(), nil, 0, false)
	assert.ErrorIs(t, err, apierrors.ErrInvalidInput)
	_, err = h.svc.ReinforceStalled(context.Background(), []string{uuid.NewString()}, 6, false)
	assert.ErrorIs(t, err, apierrors.ErrWorkerNotFound)
}

func TestRunAutomaticFollowsTheRule(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.workers.add(h.worker, "stalled", boolPtr(false), stalledState)
	h.workers.add(h.worker, "private", boolPtr(true), stalledState)

	h.svc.RunAutomatic(ctx)
	assert.Empty(t, h.workers.adds, "the rule is off by default")

	hours := 12
	_, err := h.svc.UpdateSettings(ctx, SettingsPatch{AutoReinforce: boolPtr(true), AutoStalledHours: &hours})
	require.NoError(t, err)
	h.svc.RunAutomatic(ctx)
	require.Len(t, h.workers.adds, 1)
	assert.Contains(t, h.workers.adds, h.worker.String()+":stalled")

	// The user removes a tracker; the rule leaves the torrent alone for a day
	h.workers.torrents[0].trackers = nil
	h.workers.adds = map[string][]string{}
	h.svc.RunAutomatic(ctx)
	assert.Empty(t, h.workers.adds)

	h.now = h.now.Add(reinforceMemory + time.Minute)
	h.svc.RunAutomatic(ctx)
	assert.Len(t, h.workers.adds, 1)
}

func TestHealthAggregatesPerHostWithoutPasskeys(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	secret := "https://private.example/announce/SECRETPASSKEY"
	h.workers.add(h.worker, "a", boolPtr(false), "DOWNLOADING",
		tracker(deadHostURL, 4, "timed out"), tracker(liveURL, 2, ""))
	h.workers.add(h.worker, "b", boolPtr(false), "DOWNLOADING",
		tracker(deadHostURL, 4, "timed  out"), tracker(deadHost+"/other", 4, "refused"))
	h.workers.add(h.worker, "c", boolPtr(true), "DOWNLOADING",
		tracker(secret, 2, ""), tracker(deadHostURL, 4, "timed out"))
	h.workers.add(h.worker, "d", nil, "DOWNLOADING", tracker(liveURL, 3, ""), tracker("udp://fresh.example:80", 1, ""))

	report, err := h.svc.Health(ctx, true, 0)
	require.NoError(t, err)
	assert.Equal(t, 4, report.Torrents)
	assert.False(t, report.Partial)

	hosts := map[string]HostHealth{}
	for _, host := range report.Hosts {
		hosts[host.Host] = host
		assert.NotContains(t, host.Host, "SECRETPASSKEY")
	}
	dead := hosts[deadHost]
	assert.Equal(t, 3, dead.Torrents, "a torrent with two URLs on the host counts once")
	assert.Equal(t, 3, dead.NotWorking)
	assert.Equal(t, 1, dead.PrivateTorrents)
	assert.Equal(t, "timed out", dead.TopMessage)
	assert.Equal(t, 3, dead.TopMessageCount)
	assert.True(t, dead.Failing)
	assert.Equal(t, deadHost, report.Hosts[0].Host, "failing hosts come first")

	live := hosts["udp://live.example:6969"]
	assert.Equal(t, 2, live.Torrents)
	assert.Equal(t, 1, live.Working)
	assert.Equal(t, 1, live.Updating)
	assert.False(t, live.Failing)
	assert.Equal(t, 1, hosts["udp://fresh.example:80"].NotContacted)
	assert.Equal(t, 1, hosts["https://private.example"].Working)
}

func TestHealthTracksSinceWhenAHostStartedFailing(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	torrent := h.workers.add(h.worker, "a", boolPtr(false), "DOWNLOADING", tracker(deadHostURL, 4, "timed out"))
	start := h.now

	report, err := h.svc.Health(ctx, true, 0)
	require.NoError(t, err)
	require.NotNil(t, report.Hosts[0].FailingSince)
	assert.WithinDuration(t, start, *report.Hosts[0].FailingSince, time.Second)
	assert.False(t, report.Hosts[0].Dead)

	h.now = start.Add(8 * 24 * time.Hour)
	report, err = h.svc.Health(ctx, true, 0)
	require.NoError(t, err)
	assert.WithinDuration(t, start, *report.Hosts[0].FailingSince, time.Second, "the first failure is kept")
	assert.True(t, report.Hosts[0].Dead, "failing for more than the default 7 days")
	assert.Equal(t, defaultDeadAfterDays, report.DeadAfterDays)

	report, err = h.svc.Health(ctx, false, 30)
	require.NoError(t, err)
	assert.False(t, report.Hosts[0].Dead, "the caller's days apply to the kept report")
	assert.Equal(t, 30, report.DeadAfterDays)

	// The host recovers: its record goes, and a later failure starts over
	torrent.trackers = []*entities.TaskTracker{tracker(deadHostURL, 2, "")}
	report, err = h.svc.Health(ctx, true, 0)
	require.NoError(t, err)
	assert.False(t, report.Hosts[0].Failing)
	torrent.trackers = []*entities.TaskTracker{tracker(deadHostURL, 4, "again")}
	h.now = h.now.Add(time.Hour)
	report, err = h.svc.Health(ctx, true, 0)
	require.NoError(t, err)
	assert.WithinDuration(t, h.now, *report.Hosts[0].FailingSince, time.Second)
}

func TestHealthIsPartialWhenSomethingCannotBeRead(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.workers.add(h.worker, "a", boolPtr(false), "DOWNLOADING", tracker(deadHostURL, 4, "timed out"))
	_, err := h.svc.Health(ctx, true, 0)
	require.NoError(t, err)

	// The torrent cannot be read any more: the host's record must survive
	h.workers.torrents[0].listErr = fmt.Errorf("boom")
	report, err := h.svc.Health(ctx, true, 0)
	require.NoError(t, err)
	assert.True(t, report.Partial)
	failures, err := h.svc.repo.ListFailures(ctx)
	require.NoError(t, err)
	assert.Len(t, failures, 1)

	h.workers.torrents[0].listErr = nil
	h.workers.errors[h.worker.String()] = "unreachable"
	report, err = h.svc.Health(ctx, true, 0)
	require.NoError(t, err)
	assert.True(t, report.Partial)
	assert.Equal(t, "unreachable", report.WorkerErrors[h.worker.String()])
}

func TestHealthIsKeptUntilRefreshed(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	torrent := h.workers.add(h.worker, "a", boolPtr(false), "DOWNLOADING", tracker(liveURL, 2, ""))

	first, err := h.svc.Health(ctx, false, 0)
	require.NoError(t, err)
	torrent.trackers = nil
	kept, err := h.svc.Health(ctx, false, 0)
	require.NoError(t, err)
	assert.Equal(t, first.GeneratedAt, kept.GeneratedAt)
	assert.Len(t, kept.Hosts, 1)

	fresh, err := h.svc.Health(ctx, true, 0)
	require.NoError(t, err)
	assert.Empty(t, fresh.Hosts)
}

func (h *harness) resolveFixture() {
	h.workers.add(h.worker, "plain", boolPtr(false), "DOWNLOADING",
		tracker(deadHostURL, 4, "timed out"), tracker(liveURL, 2, ""))
	h.workers.add(h.worker, "only", boolPtr(false), "DOWNLOADING", tracker(deadHostURL, 4, "timed out"))
	h.workers.add(h.worker, "private", boolPtr(true), "DOWNLOADING", tracker(deadHostURL, 4, "timed out"))
	h.workers.add(h.worker, "mixed", boolPtr(false), "DOWNLOADING",
		tracker(deadHostURL, 4, "timed out"), tracker(deadHost+"/b", 2, "works"))
	h.workers.add(h.worker, "unrelated", boolPtr(false), "DOWNLOADING", tracker(liveURL, 2, ""))
	h.workers.add(h.worker, "has-new", boolPtr(false), "DOWNLOADING",
		tracker(deadHostURL, 4, "timed out"), tracker(deadHost+"/b", 4, "timed out"), tracker(replacement, 2, ""))
}

func TestResolveRemovesDeadTrackersFromPublicTorrents(t *testing.T) {
	h := newHarness(t)
	h.resolveFixture()

	result, err := h.svc.ResolveDeadTracker(context.Background(), ResolveRequest{Host: deadHostURL, Action: ActionRemove})
	require.NoError(t, err)

	assert.Equal(t, 1, result.SkippedPrivate)
	assert.Equal(t, 4, result.Matched)
	assert.Equal(t, map[string]int{StatusApplied: 3, StatusSkipped: 1}, result.Counts)
	prefix := h.worker.String() + ":"
	assert.Equal(t, []string{deadHostURL}, h.workers.removes[prefix+"plain"])
	assert.Empty(t, h.workers.removes[prefix+"only"], "the only tracker is kept")
	assert.Empty(t, h.workers.removes[prefix+"private"])
	assert.Equal(t, []string{deadHostURL}, h.workers.removes[prefix+"mixed"], "a URL of the host that works stays")
	assert.Equal(t, []string{deadHostURL, deadHost + "/b"}, h.workers.removes[prefix+"has-new"])

	for _, outcome := range result.Results {
		if outcome.Hash == "only" {
			assert.Equal(t, ReasonLastTracker, outcome.Reason)
		}
	}
}

func TestResolveReplacesKeepingTheTier(t *testing.T) {
	h := newHarness(t)
	h.resolveFixture()

	result, err := h.svc.ResolveDeadTracker(context.Background(), ResolveRequest{Host: deadHost, Action: ActionReplace, ReplaceWith: replacement})
	require.NoError(t, err)

	assert.Equal(t, map[string]int{StatusApplied: 4}, result.Counts)
	prefix := h.worker.String() + ":"
	assert.Equal(t, []string{deadHostURL + " -> " + replacement}, h.workers.edits[prefix+"only"], "a lone tracker can be replaced")
	assert.Empty(t, h.workers.removes[prefix+"only"])
	assert.Empty(t, h.workers.edits[prefix+"has-new"], "a torrent that has the replacement just loses the dead URLs")
	assert.Equal(t, []string{deadHostURL, deadHost + "/b"}, h.workers.removes[prefix+"has-new"])
	assert.Empty(t, h.workers.edits[prefix+"private"])
}

func TestResolveDryRunAndValidation(t *testing.T) {
	h := newHarness(t)
	h.resolveFixture()
	ctx := context.Background()

	result, err := h.svc.ResolveDeadTracker(ctx, ResolveRequest{Host: deadHost, Action: ActionRemove, DryRun: true})
	require.NoError(t, err)
	assert.Equal(t, map[string]int{StatusWouldApply: 3, StatusSkipped: 1}, result.Counts)
	assert.Empty(t, h.workers.removes)
	assert.Empty(t, h.workers.edits)

	for name, req := range map[string]ResolveRequest{
		"host":          {Host: "nonsense", Action: ActionRemove},
		"action":        {Host: deadHost, Action: "burn"},
		"replace url":   {Host: deadHost, Action: ActionReplace},
		"same host":     {Host: deadHost, Action: ActionReplace, ReplaceWith: deadHost + "/other"},
		"unknown wrker": {Host: deadHost, Action: ActionRemove, WorkerIDs: []string{uuid.NewString()}},
	} {
		_, err := h.svc.ResolveDeadTracker(ctx, req)
		require.Error(t, err, name)
	}
	assert.Empty(t, h.workers.removes)
}

func TestResolveReportsATorrentThatCannotBeRead(t *testing.T) {
	h := newHarness(t)
	h.resolveFixture()
	h.workers.torrents[0].listErr = fmt.Errorf("boom")

	result, err := h.svc.ResolveDeadTracker(context.Background(), ResolveRequest{Host: deadHost, Action: ActionRemove})
	require.NoError(t, err)
	assert.Equal(t, 1, result.Counts[StatusFailed])
}

func TestStartRunsTheRuleOnEveryInterval(t *testing.T) {
	h := newHarness(t)
	h.svc.interval = 10 * time.Millisecond
	h.workers.add(h.worker, "stalled", boolPtr(false), stalledState)
	_, err := h.svc.UpdateSettings(context.Background(), SettingsPatch{AutoReinforce: boolPtr(true)})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.svc.Start(ctx)

	require.Eventually(t, func() bool {
		h.workers.mu.Lock()
		defer h.workers.mu.Unlock()
		return len(h.workers.adds) == 1
	}, 5*time.Second, 10*time.Millisecond)
}
