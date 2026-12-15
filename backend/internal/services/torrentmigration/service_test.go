package torrentmigration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeWorkers resolves worker IDs to fake qBittorrent instances
type fakeWorkers map[string]*fakeQBittorrent

func (w fakeWorkers) GetWorkerConnection(_ context.Context, id string) (*entities.Worker, *entities.WorkerConnection, error) {
	fake, ok := w[id]
	if !ok {
		return nil, nil, apierrors.ErrWorkerNotFound
	}
	return &entities.Worker{UUID: uuid.MustParse(id), Name: "worker-" + id[:4]},
		&entities.WorkerConnection{URL: fake.URL, Username: "u", Password: "p", RequestTimeout: time.Second}, nil
}

func (w fakeWorkers) ListWorkersBasic() ([]*entities.Worker, error) {
	var workers []*entities.Worker
	for id := range w {
		workers = append(workers, &entities.Worker{UUID: uuid.MustParse(id), Name: "worker-" + id[:4]})
	}
	return workers, nil
}

const (
	sourceID      = "11111111-1111-1111-1111-111111111111"
	destinationID = "22222222-2222-2222-2222-222222222222"
	otherID       = "33333333-3333-3333-3333-333333333333"
)

type harness struct {
	svc    *Service
	db     *database.Database
	src    *fakeQBittorrent
	dst    *fakeQBittorrent
	other  *fakeQBittorrent
	cancel context.CancelFunc
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		db:    database.SetupTestDBWithForeignKeys(t),
		src:   newFakeQBittorrent(t),
		dst:   newFakeQBittorrent(t),
		other: newFakeQBittorrent(t),
	}
	h.src.seed()
	h.start(t)
	return h
}

// start runs a fresh service over the harness database, as after a restart
func (h *harness) start(t *testing.T) {
	t.Helper()
	h.svc = NewService(h.db, fakeWorkers{sourceID: h.src, destinationID: h.dst, otherID: h.other})
	h.svc.pollInterval = 2 * time.Millisecond
	h.svc.errorGrace = 100 * time.Millisecond
	h.svc.appearTimeout = 200 * time.Millisecond
	h.svc.removalTimeout = 200 * time.Millisecond
	h.svc.stallUnit = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	svc := h.svc
	t.Cleanup(func() {
		cancel()
		svc.Wait()
	})
	svc.Start(ctx)
}

// stop shuts the service down the way a process exit does
func (h *harness) stop() {
	h.cancel()
	h.svc.Wait()
}

func ptr[T any](v T) *T { return &v }

func request(deleteSource bool) Request {
	return Request{
		SourceWorkerID: sourceID, DestinationWorkerID: destinationID, Hash: testHash(),
		DeleteSourceData: ptr(deleteSource), SourcePeers: []string{"10.0.0.5:6881"}, RequestedBy: "tester",
	}
}

func (h *harness) migrate(t *testing.T, req Request) *Migration {
	t.Helper()
	out, err := h.svc.Migrate(context.Background(), req)
	require.NoError(t, err)
	m, ok := out.(*Migration)
	require.True(t, ok, "expected a migration, got %T", out)
	return m
}

func (h *harness) waitFor(t *testing.T, id string, statuses ...string) *Migration {
	t.Helper()
	var m *Migration
	require.Eventually(t, func() bool {
		var err error
		m, err = h.svc.Get(id)
		require.NoError(t, err)
		return slices.Contains(statuses, m.Status)
	}, 5*time.Second, 2*time.Millisecond, "migration never reached %v: %+v", statuses, m)
	return m
}

func (h *harness) waitPhase(t *testing.T, id, phase string) {
	t.Helper()
	require.Eventually(t, func() bool {
		m, err := h.svc.Get(id)
		require.NoError(t, err)
		return m.Phase == phase
	}, 5*time.Second, time.Millisecond, "migration never reached phase %s", phase)
}

func TestMigrateCopiesVerifiesAndRemovesSource(t *testing.T) {
	h := newHarness(t)
	m := h.migrate(t, request(true))
	assert.Equal(t, StatusRunning, m.Status)
	assert.Equal(t, "worker-1111", m.Source.WorkerName)

	done := h.waitFor(t, m.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	assert.Equal(t, PhaseDone, done.Phase)
	assert.Equal(t, int64(10), done.WantedBytes)
	assert.Equal(t, int64(10), done.CompletedBytes)
	assert.InDelta(t, 100, done.Progress, 0.001)
	require.NotNil(t, done.PreexistingBytes)
	assert.Zero(t, *done.PreexistingBytes)
	assert.Equal(t, 1, done.VerifyAttempts)
	assert.NotNil(t, done.FinishedAt)
	assert.Equal(t, "source torrent and its files removed", done.Message)

	// The source is gone, together with its files
	assert.Nil(t, h.src.get(testHash()))
	deletes := h.src.formsOf("/api/v2/torrents/delete")
	require.Len(t, deletes, 1)
	assert.Equal(t, "true", deletes[0]["deleteFiles"])

	// The destination matches the source configuration
	dst := h.dst.get(testHash())
	require.NotNil(t, dst)
	assert.Equal(t, "My Torrent", dst.Name)
	assert.Equal(t, "games", dst.Category)
	assert.ElementsMatch(t, []string{"keep", "yellow"}, dst.Tags)
	assert.Equal(t, 2.0, dst.RatioLimit)
	assert.Equal(t, int64(1440), dst.SeedingLimit)
	assert.True(t, dst.SuperSeeding)
	assert.Equal(t, "uploading", dst.State)
	assert.Equal(t, "dir/a renamed.iso", dst.Files[0].Name)
	assert.Equal(t, 0, dst.Files[1].Priority, "deselected files stay deselected")

	adds := h.dst.formsOf("/api/v2/torrents/add")
	require.Len(t, adds, 1)
	assert.Equal(t, "true", adds[0]["stopped"])
	assert.Equal(t, "true", adds[0]["paused"])
	assert.Equal(t, "5000", adds[0]["upLimit"])
	assert.Equal(t, "Original", adds[0]["contentLayout"])
	peers := h.dst.formsOf("/api/v2/torrents/addPeers")
	require.Len(t, peers, 1)
	assert.Equal(t, "10.0.0.5:6881", peers[0]["peers"])
	assert.Equal(t, 2, h.dst.count("/api/v2/torrents/recheck"), "one inspection and one verification")
}

func TestMigrateKeepsSourceFilesWhenAsked(t *testing.T) {
	h := newHarness(t)
	m := h.migrate(t, request(false))
	done := h.waitFor(t, m.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	deletes := h.src.formsOf("/api/v2/torrents/delete")
	require.Len(t, deletes, 1)
	assert.Equal(t, "false", deletes[0]["deleteFiles"])
	assert.Equal(t, "source torrent removed, its files kept", done.Message)
}

func TestMigratePreservesStoppedState(t *testing.T) {
	h := newHarness(t)
	h.src.update(testHash(), func(t *fakeTorrent) { t.State = "stoppedUP" })
	m := h.migrate(t, request(true))
	done := h.waitFor(t, m.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	assert.Contains(t, done.Warnings[0], "the source torrent is stopped")
	assert.Equal(t, "stoppedUP", h.dst.get(testHash()).State)
}

func TestMigrateValidatesBeforeAnySideEffect(t *testing.T) {
	h := newHarness(t)
	tests := []struct {
		name   string
		change func(*Request)
		want   error
		text   string
	}{
		{"missing delete choice", func(r *Request) { r.DeleteSourceData = nil }, apierrors.ErrInvalidInput, "delete_source_data"},
		{"bad hash", func(r *Request) { r.Hash = "xyz" }, apierrors.ErrInvalidInput, "hash"},
		{"bad peer", func(r *Request) { r.SourcePeers = []string{"nope"} }, apierrors.ErrInvalidInput, "host:port"},
		{"too many peers", func(r *Request) {
			r.SourcePeers = slices.Repeat([]string{"1.2.3.4:1"}, 11)
		}, apierrors.ErrInvalidInput, "at most"},
		{"bad stall timeout", func(r *Request) { r.StallTimeoutMinutes = -1 }, apierrors.ErrInvalidInput, "stall_timeout"},
		{"same worker", func(r *Request) { r.DestinationWorkerID = sourceID }, apierrors.ErrInvalidInput, "different"},
		{"unknown worker", func(r *Request) { r.DestinationWorkerID = uuid.NewString() }, apierrors.ErrWorkerNotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := request(true)
			tt.change(&req)
			_, err := h.svc.Migrate(context.Background(), req)
			require.ErrorIs(t, err, tt.want)
			assert.Contains(t, err.Error(), tt.text)
		})
	}

	req := request(true)
	req.Hash = "ffffffffffffffffffffffffffffffffffffffff"
	_, err := h.svc.Migrate(context.Background(), req)
	require.Error(t, err)
	assert.Equal(t, CodeSourceNotFound, codeOf(err))

	list, err := h.svc.List(ListFilter{})
	require.NoError(t, err)
	assert.Empty(t, list)
	assert.Zero(t, h.dst.count("/api/v2/torrents/add"))
}

func TestDryRunChangesNothing(t *testing.T) {
	h := newHarness(t)
	req := request(true)
	req.DryRun = true
	out, err := h.svc.Migrate(context.Background(), req)
	require.NoError(t, err)
	plan, ok := out.(*Plan)
	require.True(t, ok)
	assert.Equal(t, "My Torrent", plan.Name)
	assert.Equal(t, int64(10), plan.WantedBytes)
	assert.Equal(t, int64(30), plan.TotalSize)
	assert.Equal(t, 2, plan.Files)
	assert.Equal(t, 1, plan.SkippedFiles)
	assert.Equal(t, "(destination default)", plan.SavePath)
	require.NotNil(t, plan.DestinationFree)

	list, err := h.svc.List(ListFilter{})
	require.NoError(t, err)
	assert.Empty(t, list)
	assert.Empty(t, h.dst.formsOf("/api/v2/torrents/add"))
	assert.Empty(t, h.src.formsOf("/api/v2/torrents/delete"))

	h.src.set(func(f *fakeQBittorrent) { f.NoExport = true })
	_, err = h.svc.Migrate(context.Background(), req)
	assert.Equal(t, CodeExportUnsupported, codeOf(err))
}

func TestDestinationThatAlreadyHasTheTorrentIsLeftAlone(t *testing.T) {
	h := newHarness(t)
	h.dst.seed()
	m := h.migrate(t, request(true))
	failed := h.waitFor(t, m.ID, StatusFailed, StatusCompleted)
	assert.Equal(t, CodeDestinationExists, failed.ErrorCode)
	assert.True(t, failed.Resumable)
	assert.Empty(t, h.dst.formsOf("/api/v2/torrents/delete"))
	assert.Empty(t, h.src.formsOf("/api/v2/torrents/delete"))
	assert.NotNil(t, h.dst.get(testHash()))
	assert.NotNil(t, h.src.get(testHash()))

	// Cancel has nothing of its own to remove there
	canceled, err := h.svc.Cancel(context.Background(), m.ID, true)
	require.NoError(t, err)
	canceled = h.waitFor(t, canceled.ID, StatusCanceled)
	assert.Contains(t, canceled.Message, "nothing was added")
	assert.NotNil(t, h.dst.get(testHash()))
}

func TestAdoptExistingDestination(t *testing.T) {
	h := newHarness(t)
	h.dst.seed()
	h.dst.update(testHash(), func(t *fakeTorrent) { t.Name = "Their Name" })
	req := request(true)
	req.AdoptExisting = true
	m := h.migrate(t, req)
	done := h.waitFor(t, m.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	assert.False(t, done.DestinationCreated)
	assert.Empty(t, h.dst.formsOf("/api/v2/torrents/add"))
	assert.Equal(t, "Their Name", h.dst.get(testHash()).Name, "an adopted torrent is not reconfigured")
	assert.Nil(t, h.src.get(testHash()))

	h2 := newHarness(t)
	_, err := h2.svc.Migrate(context.Background(), req)
	require.NoError(t, err)
	list, err := h2.svc.List(ListFilter{Status: StatusFailed})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		list, err = h2.svc.List(ListFilter{Status: StatusFailed})
		require.NoError(t, err)
		return len(list) == 1
	}, 5*time.Second, time.Millisecond)
	assert.Equal(t, CodeDestinationMissing, list[0].ErrorCode)
}

func TestExistingPartialDataAtDestinationStopsTheMigration(t *testing.T) {
	h := newHarness(t)
	h.dst.set(func(f *fakeQBittorrent) { f.diskData[testHash()] = 4 })
	m := h.migrate(t, request(true))
	failed := h.waitFor(t, m.ID, StatusFailed, StatusCompleted)
	assert.Equal(t, CodeDestinationHasData, failed.ErrorCode)
	assert.False(t, failed.DestinationCreated)

	deletes := h.dst.formsOf("/api/v2/torrents/delete")
	require.Len(t, deletes, 1)
	assert.Equal(t, "false", deletes[0]["deleteFiles"], "files that may not be ours are kept")
	assert.Nil(t, h.dst.get(testHash()))
	assert.NotNil(t, h.src.get(testHash()))
	assert.Zero(t, h.dst.count("/api/v2/torrents/start"), "nothing was downloaded")

	req := request(true)
	req.AllowExistingData = true
	m = h.migrate(t, req)
	done := h.waitFor(t, m.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	require.NotNil(t, done.PreexistingBytes)
	assert.Equal(t, int64(4), *done.PreexistingBytes)
}

func TestCompleteDataAtDestinationIsReused(t *testing.T) {
	h := newHarness(t)
	h.dst.set(func(f *fakeQBittorrent) {
		f.diskData[testHash()] = 10
		f.Step = 0
	})
	m := h.migrate(t, request(true))
	done := h.waitFor(t, m.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	assert.Contains(t, done.Warnings, "the destination already had 10 bytes of this torrent at its save path")
}

func TestStalledMigrationFailsKeepsSourceAndResumes(t *testing.T) {
	h := newHarness(t)
	h.dst.set(func(f *fakeQBittorrent) { f.Step = 0 })
	req := request(true)
	req.StallTimeoutMinutes = 1
	m := h.migrate(t, req)
	failed := h.waitFor(t, m.ID, StatusFailed, StatusCompleted)
	assert.Equal(t, CodeStalled, failed.ErrorCode)
	assert.Equal(t, PhaseTransferring, failed.Phase)
	assert.Contains(t, failed.Error, "the source torrent is uploading")
	assert.NotNil(t, h.src.get(testHash()))
	assert.NotNil(t, h.dst.get(testHash()))

	h.dst.set(func(f *fakeQBittorrent) { f.Step = 3 })
	resumed, err := h.svc.Resume(context.Background(), m.ID)
	require.NoError(t, err)
	assert.Equal(t, StatusRunning, resumed.Status)
	done := h.waitFor(t, m.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	assert.Len(t, h.dst.formsOf("/api/v2/torrents/add"), 1, "resume does not add twice")

	_, err = h.svc.Resume(context.Background(), m.ID)
	assert.ErrorIs(t, err, ErrNotResumable)
}

func TestVerificationRetriesCorruptPieces(t *testing.T) {
	h := newHarness(t)
	h.dst.set(func(f *fakeQBittorrent) { f.CorruptRechecks = 1 })
	m := h.migrate(t, request(true))
	done := h.waitFor(t, m.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	assert.Equal(t, 2, done.VerifyAttempts)
	assert.Contains(t, done.Warnings, "the recheck found missing or corrupt pieces on the destination; downloading them again")
}

func TestVerificationGivesUpAndKeepsSource(t *testing.T) {
	h := newHarness(t)
	h.dst.set(func(f *fakeQBittorrent) { f.CorruptRechecks = maxVerifyAttempts })
	m := h.migrate(t, request(true))
	failed := h.waitFor(t, m.ID, StatusFailed, StatusCompleted)
	assert.Equal(t, CodeVerificationFailed, failed.ErrorCode)
	assert.NotNil(t, h.src.get(testHash()))
	assert.Empty(t, h.src.formsOf("/api/v2/torrents/delete"))
}

func TestCancelDuringTransferRemovesOnlyWhatTheMigrationAdded(t *testing.T) {
	for _, deleteData := range []bool{false, true} {
		t.Run(fmt.Sprintf("delete_destination_data=%v", deleteData), func(t *testing.T) {
			h := newHarness(t)
			h.dst.set(func(f *fakeQBittorrent) { f.Step = 0 })
			m := h.migrate(t, request(true))
			h.waitPhase(t, m.ID, PhaseTransferring)

			_, err := h.svc.Cancel(context.Background(), m.ID, deleteData)
			require.NoError(t, err)
			canceled := h.waitFor(t, m.ID, StatusCanceled, StatusFailed)
			require.Equal(t, StatusCanceled, canceled.Status, canceled.Error)
			assert.False(t, canceled.Cancelable)

			deletes := h.dst.formsOf("/api/v2/torrents/delete")
			require.Len(t, deletes, 1)
			assert.Equal(t, fmt.Sprint(deleteData), deletes[0]["deleteFiles"])
			assert.Nil(t, h.dst.get(testHash()))
			assert.NotNil(t, h.src.get(testHash()))
			assert.Empty(t, h.src.formsOf("/api/v2/torrents/delete"))

			_, err = h.svc.Cancel(context.Background(), m.ID, deleteData)
			assert.ErrorIs(t, err, ErrNotCancelable)
		})
	}
}

func TestCancelKeepsFilesWhenDestinationHadData(t *testing.T) {
	h := newHarness(t)
	h.dst.set(func(f *fakeQBittorrent) {
		f.diskData[testHash()] = 3
		f.Step = 0
	})
	req := request(true)
	req.AllowExistingData = true
	m := h.migrate(t, req)
	h.waitPhase(t, m.ID, PhaseTransferring)
	_, err := h.svc.Cancel(context.Background(), m.ID, true)
	require.NoError(t, err)
	h.waitFor(t, m.ID, StatusCanceled)
	deletes := h.dst.formsOf("/api/v2/torrents/delete")
	require.Len(t, deletes, 1)
	assert.Equal(t, "false", deletes[0]["deleteFiles"])
}

func TestCompletedMigrationCannotBeCanceled(t *testing.T) {
	h := newHarness(t)
	m := h.migrate(t, request(true))
	h.waitFor(t, m.ID, StatusCompleted)
	_, err := h.svc.Cancel(context.Background(), m.ID, true)
	assert.ErrorIs(t, err, ErrNotCancelable)
	assert.NotNil(t, h.dst.get(testHash()))
}

func TestConcurrentRequestsForTheSameTorrent(t *testing.T) {
	h := newHarness(t)
	h.dst.set(func(f *fakeQBittorrent) { f.Step = 0 })
	first := h.migrate(t, request(true))

	again := h.migrate(t, request(true))
	assert.Equal(t, first.ID, again.ID)
	assert.True(t, again.Reused)

	elsewhere := request(true)
	elsewhere.DestinationWorkerID = otherID
	_, err := h.svc.Migrate(context.Background(), elsewhere)
	assert.ErrorIs(t, err, ErrMigrationConflict)

	h.waitPhase(t, first.ID, PhaseTransferring)
	_, err = h.svc.Cancel(context.Background(), first.ID, true)
	require.NoError(t, err)
	h.waitFor(t, first.ID, StatusCanceled)

	// Once the first one ended, the torrent can be migrated elsewhere
	other := h.migrate(t, elsewhere)
	done := h.waitFor(t, other.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	assert.NotNil(t, h.other.get(testHash()))
}

func TestResumeRefusesWhileAnotherMigrationRuns(t *testing.T) {
	h := newHarness(t)
	h.dst.seed()
	failed := h.migrate(t, request(true))
	h.waitFor(t, failed.ID, StatusFailed)

	h.other.set(func(f *fakeQBittorrent) { f.Step = 0 })
	elsewhere := request(true)
	elsewhere.DestinationWorkerID = otherID
	running := h.migrate(t, elsewhere)
	_, err := h.svc.Resume(context.Background(), failed.ID)
	assert.ErrorIs(t, err, ErrMigrationConflict)
	_, err = h.svc.Cancel(context.Background(), running.ID, false)
	require.NoError(t, err)
}

func TestMigrationSurvivesARestart(t *testing.T) {
	h := newHarness(t)
	h.dst.set(func(f *fakeQBittorrent) { f.Step = 0 })
	m := h.migrate(t, request(true))
	h.waitPhase(t, m.ID, PhaseTransferring)
	h.stop()

	interrupted, err := h.svc.Get(m.ID)
	require.NoError(t, err)
	assert.Equal(t, StatusRunning, interrupted.Status, "a shutdown is not a failure")

	h.dst.set(func(f *fakeQBittorrent) { f.Step = 10 })
	h.start(t)
	done := h.waitFor(t, m.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	assert.Len(t, h.dst.formsOf("/api/v2/torrents/add"), 1)
}

func TestRestartAfterAddBeforeCheckpoint(t *testing.T) {
	h := newHarness(t)
	h.stop()
	// Simulate a crash right after the add: phase still "adding", the torrent
	// already on the destination
	snapHash := testHash()
	h.dst.set(func(f *fakeQBittorrent) {
		f.torrents[snapHash] = &fakeTorrent{Hash: snapHash, Name: "My Torrent", State: "stoppedDL",
			Files: []qbtFile{{Index: 0, Name: "dir/a.iso", Size: 10, Priority: 1}, {Index: 1, Name: "dir/b.txt", Size: 20, Priority: 1}}}
	})
	snap, _, err := inspectSource(context.Background(), &workerClient{api: mustClient(t, h.src)}, snapHash)
	require.NoError(t, err)
	record := &models.TorrentMigration{
		SourceWorkerUUID: uuid.MustParse(sourceID), DestinationWorkerUUID: uuid.MustParse(destinationID),
		Hash: snapHash, Status: StatusRunning, Phase: PhaseAdding, PreexistingBytes: -1,
		Options: `{"delete_source_data":true,"stall_timeout_minutes":60}`, Snapshot: mustJSON(t, snap), StartedAt: time.Now().UTC(),
	}
	require.NoError(t, h.db.DB.Create(record).Error)

	h.start(t)
	done := h.waitFor(t, record.UUID.String(), StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	assert.Empty(t, h.dst.formsOf("/api/v2/torrents/add"), "the existing add is reused")
	assert.Equal(t, "dir/a renamed.iso", h.dst.get(snapHash).Files[0].Name)
}

func TestSourceFailures(t *testing.T) {
	tests := []struct {
		name   string
		source func(*fakeTorrent)
		fake   func(*fakeQBittorrent)
		code   string
	}{
		{"incomplete", func(t *fakeTorrent) { t.Completed = 5; t.State = "downloading" }, func(f *fakeQBittorrent) { f.Step = 0 }, CodeSourceIncomplete},
		{"checking", func(t *fakeTorrent) { t.State = "checkingUP"; t.checksLeft = 1000 }, nil, CodeSourceNotReady},
		{"missing files", func(t *fakeTorrent) { t.State = "missingFiles" }, nil, CodeSourceNotReady},
		{"no export", nil, func(f *fakeQBittorrent) { f.NoExport = true }, CodeExportUnsupported},
		{"wrong export", nil, func(f *fakeQBittorrent) { f.ExportData = otherTorrent }, CodeIdentityMismatch},
		{"invalid export", nil, func(f *fakeQBittorrent) { f.ExportData = "garbage" }, CodeIdentityMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.dst.set(func(f *fakeQBittorrent) { f.Step = 0 })
			if tt.source != nil {
				h.src.update(testHash(), tt.source)
			}
			if tt.fake != nil {
				h.src.set(tt.fake)
			}
			m := h.migrate(t, request(true))
			failed := h.waitFor(t, m.ID, StatusFailed, StatusCompleted)
			assert.Equal(t, tt.code, failed.ErrorCode, failed.Error)
			assert.Nil(t, h.dst.get(testHash()), "nothing was added to the destination")
			assert.NotNil(t, h.src.get(testHash()))
		})
	}
}

func TestDestinationFailures(t *testing.T) {
	t.Run("torrent removed during transfer", func(t *testing.T) {
		h := newHarness(t)
		h.dst.set(func(f *fakeQBittorrent) { f.Step = 0 })
		m := h.migrate(t, request(true))
		h.waitPhase(t, m.ID, PhaseTransferring)
		h.dst.set(func(f *fakeQBittorrent) { delete(f.torrents, testHash()) })
		failed := h.waitFor(t, m.ID, StatusFailed)
		assert.Equal(t, CodeDestinationMissing, failed.ErrorCode)
		assert.NotNil(t, h.src.get(testHash()))
	})
	t.Run("torrent in error", func(t *testing.T) {
		h := newHarness(t)
		h.dst.set(func(f *fakeQBittorrent) { f.Step = 0 })
		m := h.migrate(t, request(true))
		h.waitPhase(t, m.ID, PhaseTransferring)
		require.Eventually(t, func() bool { return h.dst.get(testHash()).State == "stalledDL" }, 5*time.Second, time.Millisecond)
		h.dst.update(testHash(), func(t *fakeTorrent) { t.State = "error" })
		failed := h.waitFor(t, m.ID, StatusFailed)
		assert.Equal(t, CodeDestinationError, failed.ErrorCode)
	})
	t.Run("unreachable beyond the grace period", func(t *testing.T) {
		h := newHarness(t)
		h.dst.set(func(f *fakeQBittorrent) { f.Step = 0 })
		m := h.migrate(t, request(true))
		h.waitPhase(t, m.ID, PhaseTransferring)
		h.dst.set(func(f *fakeQBittorrent) { f.FailInfo = true })
		failed := h.waitFor(t, m.ID, StatusFailed)
		assert.Equal(t, CodeWorkerError, failed.ErrorCode)
		assert.Contains(t, failed.Error, "status 500")
		assert.NotNil(t, h.src.get(testHash()))
	})
	t.Run("added torrent never listed", func(t *testing.T) {
		h := newHarness(t)
		h.dst.set(func(f *fakeQBittorrent) { f.HiddenAfterAdd = 1 << 30 })
		m := h.migrate(t, request(true))
		failed := h.waitFor(t, m.ID, StatusFailed)
		assert.Equal(t, CodeDestinationError, failed.ErrorCode)
	})
	t.Run("rollback failure is reported", func(t *testing.T) {
		h := newHarness(t)
		h.dst.set(func(f *fakeQBittorrent) { f.Step = 0 })
		m := h.migrate(t, request(true))
		h.waitPhase(t, m.ID, PhaseTransferring)
		h.dst.set(func(f *fakeQBittorrent) { f.FailInfo = true })
		h.dst.Close()
		_, err := h.svc.Cancel(context.Background(), m.ID, false)
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			failed, err := h.svc.Get(m.ID)
			require.NoError(t, err)
			return failed.ErrorCode == CodeRollbackFailed && failed.Cancelable
		}, 5*time.Second, time.Millisecond, "%+v", h.dst)
	})
}

func TestSourceRemovedExternallyBeforeTheEnd(t *testing.T) {
	h := newHarness(t)
	h.dst.set(func(f *fakeQBittorrent) { f.Step = 0 })
	m := h.migrate(t, request(true))
	h.waitPhase(t, m.ID, PhaseTransferring)
	h.src.set(func(f *fakeQBittorrent) { delete(f.torrents, testHash()) })
	h.dst.set(func(f *fakeQBittorrent) { f.Step = 10 })
	done := h.waitFor(t, m.ID, StatusCompleted, StatusFailed)
	require.Equal(t, StatusCompleted, done.Status, done.Error)
	assert.Empty(t, h.src.formsOf("/api/v2/torrents/delete"))
}

func TestListAndGet(t *testing.T) {
	h := newHarness(t)
	m := h.migrate(t, request(true))
	h.waitFor(t, m.ID, StatusCompleted)

	for _, filter := range []ListFilter{{}, {Status: StatusCompleted}, {WorkerID: destinationID}, {Hash: testHash()}} {
		list, err := h.svc.List(filter)
		require.NoError(t, err)
		require.Len(t, list, 1, "%+v", filter)
		assert.Equal(t, m.ID, list[0].ID)
		assert.Equal(t, "worker-2222", list[0].Destination.WorkerName)
	}
	list, err := h.svc.List(ListFilter{Status: StatusFailed})
	require.NoError(t, err)
	assert.Empty(t, list)
	_, err = h.svc.List(ListFilter{WorkerID: "nope"})
	assert.ErrorIs(t, err, apierrors.ErrInvalidUUID)

	_, err = h.svc.Get(uuid.NewString())
	assert.ErrorIs(t, err, ErrMigrationNotFound)
	_, err = h.svc.Get("nope")
	assert.ErrorIs(t, err, apierrors.ErrInvalidUUID)
	_, err = h.svc.Resume(context.Background(), uuid.NewString())
	assert.ErrorIs(t, err, ErrMigrationNotFound)
	_, err = h.svc.Cancel(context.Background(), uuid.NewString(), false)
	assert.True(t, errors.Is(err, ErrMigrationNotFound))
}

func mustClient(t *testing.T, fake *fakeQBittorrent) *apiClient {
	t.Helper()
	client, err := newAPIClient(&entities.WorkerConnection{URL: fake.URL, Username: "u", Password: "p"})
	require.NoError(t, err)
	return client
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	return string(data)
}
