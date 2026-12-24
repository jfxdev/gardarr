package cleanup

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	categoryrepo "github.com/jfxdev/gardarr/internal/repository/category"
	cleanuprepo "github.com/jfxdev/gardarr/internal/repository/cleanup"
	"github.com/jfxdev/gardarr/internal/schemas"
	pkgerrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/stretchr/testify/require"
)

type bulkCall struct {
	WorkerID string
	Action   string
	Purge    bool
	Hashes   []string
}

type fakeWorkers struct {
	mu       sync.Mutex
	workers  []*entities.Worker
	tasks    map[uuid.UUID][]*entities.Task
	listErr  map[uuid.UUID]error
	free     map[uuid.UUID]int64
	freeErr  error
	bulkErr  error
	bulkFail map[string]string
	// failBulkCall makes the nth bulk call (1-based) fail, the others work
	failBulkCall int
	bulkCalls    int
	calls        []bulkCall
	// trackers maps a hash to its live tracker list; trackerErr makes a lookup fail
	trackers     map[string][]*entities.TaskTracker
	trackerErr   map[string]error
	trackerReads map[string]int
	// removedTags maps a hash to the tags taken off it; removeErr makes the removal fail
	removedTags map[string][]string
	removeErr   error
}

func (f *fakeWorkers) ListWorkersBasic() ([]*entities.Worker, error) { return f.workers, nil }

func (f *fakeWorkers) GetWorker(_ context.Context, id string) (*entities.Worker, error) {
	for _, w := range f.workers {
		if w.UUID.String() == id {
			return w, nil
		}
	}
	return nil, pkgerrors.ErrWorkerNotFound
}

func (f *fakeWorkers) ListWorkerTasks(_ context.Context, id string) ([]*entities.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	parsed, _ := uuid.Parse(id)
	if err := f.listErr[parsed]; err != nil {
		return nil, err
	}
	return f.tasks[parsed], nil
}

func (f *fakeWorkers) BulkTaskAction(_ context.Context, schema schemas.BulkTaskActionSchema) (*entities.BulkTaskActionResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bulkCalls++
	if f.bulkErr != nil {
		return nil, f.bulkErr
	}
	if f.bulkCalls == f.failBulkCall {
		return nil, errors.New("bulk call refused")
	}
	call := bulkCall{Action: schema.Action, Purge: schema.Purge}
	for _, item := range schema.Items {
		call.WorkerID = item.WorkerID
		call.Hashes = append(call.Hashes, item.Hash)
	}
	f.calls = append(f.calls, call)
	return &entities.BulkTaskActionResult{Succeeded: len(call.Hashes), Failed: f.bulkFail}, nil
}

func (f *fakeWorkers) ListWorkerTaskTrackers(_ context.Context, _, taskID string) ([]*entities.TaskTracker, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.trackerReads == nil {
		f.trackerReads = map[string]int{}
	}
	f.trackerReads[taskID]++
	if err := f.trackerErr[taskID]; err != nil {
		return nil, err
	}
	return f.trackers[taskID], nil
}

func (f *fakeWorkers) RemoveWorkerTaskTags(_ context.Context, _, taskID string, tags []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.removeErr != nil {
		return f.removeErr
	}
	if f.removedTags == nil {
		f.removedTags = map[string][]string{}
	}
	for _, hash := range strings.Split(taskID, "|") {
		f.removedTags[hash] = append(f.removedTags[hash], tags...)
	}
	return nil
}

func (f *fakeWorkers) WorkerFreeSpace(_ context.Context, id string) (int64, error) {
	if f.freeErr != nil {
		return 0, f.freeErr
	}
	parsed, _ := uuid.Parse(id)
	return f.free[parsed], nil
}

func (f *fakeWorkers) actions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var result []string
	for _, call := range f.calls {
		result = append(result, call.Action+":"+strings.Join(call.Hashes, ","))
	}
	return result
}

type fakeCategories struct{ list []*entities.Category }

func (f *fakeCategories) ListCategories(context.Context) ([]*entities.Category, error) {
	return f.list, nil
}

type fakeEvents struct {
	mu     sync.Mutex
	events []*entities.Event
}

func (f *fakeEvents) Record(_ context.Context, event *entities.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, event)
	return nil
}

func (f *fakeEvents) types() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var result []string
	for _, event := range f.events {
		result = append(result, event.Type)
	}
	return result
}

type harness struct {
	svc        *Service
	db         *database.Database
	workers    *fakeWorkers
	categories *fakeCategories
	events     *fakeEvents
	worker     *entities.Worker
}

const gb = 1 << 30

func newHarness(t *testing.T) *harness {
	t.Helper()
	db := database.SetupTestDBWithForeignKeys(t)
	worker := &entities.Worker{UUID: uuid.New(), Name: "seedbox"}
	require.NoError(t, db.DB.Create(&models.Worker{UUID: worker.UUID, Name: worker.Name, Address: "http://qbt"}).Error)

	h := &harness{
		db:         db,
		worker:     worker,
		workers:    &fakeWorkers{workers: []*entities.Worker{worker}, tasks: map[uuid.UUID][]*entities.Task{}, listErr: map[uuid.UUID]error{}, free: map[uuid.UUID]int64{}},
		categories: &fakeCategories{},
		events:     &fakeEvents{},
	}
	h.svc = newService(cleanuprepo.NewRepository(db), h.workers, h.categories, h.events, time.Minute)
	return h
}

func (h *harness) addCategory(t *testing.T, name string) string {
	t.Helper()
	row := models.Category{ID: uuid.NewString(), Name: name}
	require.NoError(t, h.db.DB.Create(&row).Error)
	h.categories.list = append(h.categories.list, &entities.Category{ID: row.ID, Name: name})
	return row.ID
}

func ptr[T any](v T) *T { return &v }

func (h *harness) setRule(t *testing.T, scope string, patch RulePatch) *Rule {
	t.Helper()
	rule, err := h.svc.SetRule(context.Background(), scope, patch)
	require.NoError(t, err)
	return rule
}

func seeding(hash, category string, ratio float64, seedMinutes int64, tags ...string) *entities.Task {
	seconds := seedMinutes * 60
	return &entities.Task{
		Hash: hash, Name: "torrent " + hash, Category: category, State: "UPLOADING", Progress: 100,
		Ratio: ratio, SeedingTime: &seconds, Tags: tags, Private: ptr(false), Size: 1000,
	}
}

func downloading(hash, state string) *entities.Task {
	return &entities.Task{Hash: hash, Name: "dl " + hash, State: state, Progress: 40}
}

func TestSetRuleCreatesDisabledRule(t *testing.T) {
	h := newHarness(t)
	rule := h.setRule(t, DefaultScope, RulePatch{MinRatio: ptr(2.0), Action: ptr(ActionRemove)})

	require.False(t, rule.Enabled, "rules start disabled")
	require.Equal(t, DefaultScope, rule.Scope)
	require.Equal(t, ConditionAny, rule.Condition)
	require.InDelta(t, 2.0, *rule.MinRatio, 0.0001)

	h.workers.tasks[h.worker.UUID] = []*entities.Task{seeding("a", "", 9, 99999)}
	plan, err := h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Empty(t, h.workers.actions(), "a disabled rule never acts")
	require.Empty(t, plan.Workers[0].Torrents)
}

func TestSetRuleValidation(t *testing.T) {
	h := newHarness(t)
	categoryID := h.addCategory(t, "Cinema")
	cases := []struct {
		name  string
		scope string
		patch RulePatch
		want  error
	}{
		{"missing action", DefaultScope, RulePatch{MinRatio: ptr(1.0)}, ErrInvalid},
		{"missing goal", DefaultScope, RulePatch{Action: ptr(ActionPause)}, ErrInvalid},
		{"negative ratio", DefaultScope, RulePatch{MinRatio: ptr(-1.0), Action: ptr(ActionPause)}, ErrInvalid},
		{"negative minutes", DefaultScope, RulePatch{MinSeedMinutes: ptr(-5), Action: ptr(ActionPause)}, ErrInvalid},
		{"zero goals", DefaultScope, RulePatch{MinRatio: ptr(0.0), MinSeedMinutes: ptr(0), Action: ptr(ActionPause)}, ErrInvalid},
		{"bad action", DefaultScope, RulePatch{MinRatio: ptr(1.0), Action: ptr("explode")}, ErrInvalid},
		{"bad condition", DefaultScope, RulePatch{MinRatio: ptr(1.0), Action: ptr(ActionPause), Condition: ptr("some")}, ErrInvalid},
		{"blank scope", " ", RulePatch{MinRatio: ptr(1.0), Action: ptr(ActionPause)}, ErrInvalid},
		{"unknown category", uuid.NewString(), RulePatch{MinRatio: ptr(1.0), Action: ptr(ActionPause)}, ErrNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.svc.SetRule(context.Background(), tc.scope, tc.patch)
			require.ErrorIs(t, err, tc.want)
		})
	}
	rules, err := h.svc.ListRules(context.Background())
	require.NoError(t, err)
	require.Empty(t, rules, "a rejected request stores nothing")

	_, err = h.svc.SetRule(context.Background(), categoryID, RulePatch{MinRatio: ptr(1.5), Action: ptr(ActionRemove)})
	require.NoError(t, err)
}

func TestSetRuleOnlyChangesSentFields(t *testing.T) {
	h := newHarness(t)
	h.setRule(t, DefaultScope, RulePatch{MinRatio: ptr(2.0), MinSeedMinutes: ptr(60), Action: ptr(ActionRemove), Condition: ptr(ConditionAll)})

	rule := h.setRule(t, DefaultScope, RulePatch{Enabled: ptr(true)})
	require.True(t, rule.Enabled)
	require.Equal(t, ActionRemove, rule.Action)
	require.Equal(t, ConditionAll, rule.Condition)
	require.InDelta(t, 2.0, *rule.MinRatio, 0.0001)
	require.Equal(t, 60, *rule.MinSeedMinutes)

	rule = h.setRule(t, DefaultScope, RulePatch{MinRatio: ptr(0.0)})
	require.Nil(t, rule.MinRatio, "0 removes a goal")
	require.Equal(t, 60, *rule.MinSeedMinutes)

	_, err := h.svc.SetRule(context.Background(), DefaultScope, RulePatch{MinSeedMinutes: ptr(0)})
	require.ErrorIs(t, err, ErrInvalid, "the last goal cannot be removed")
	stored, err := h.svc.GetRule(context.Background(), DefaultScope)
	require.NoError(t, err)
	require.Equal(t, 60, *stored.MinSeedMinutes)
}

func TestDeleteRuleAndCategoryCascade(t *testing.T) {
	h := newHarness(t)
	categoryID := h.addCategory(t, "Cinema")
	h.setRule(t, categoryID, RulePatch{MinRatio: ptr(1.0), Action: ptr(ActionPause)})
	h.setRule(t, DefaultScope, RulePatch{MinRatio: ptr(1.0), Action: ptr(ActionPause)})

	rules, err := h.svc.ListRules(context.Background())
	require.NoError(t, err)
	require.Len(t, rules, 2)
	require.Equal(t, DefaultScope, rules[0].Scope, "the default rule comes first")
	require.Equal(t, "Cinema", rules[1].CategoryName)

	require.NoError(t, h.svc.DeleteRule(context.Background(), DefaultScope))
	require.ErrorIs(t, h.svc.DeleteRule(context.Background(), DefaultScope), ErrNotFound)
	_, err = h.svc.GetRule(context.Background(), DefaultScope)
	require.ErrorIs(t, err, ErrNotFound)

	require.NoError(t, categoryrepo.NewRepository(h.db).DeleteCategory(context.Background(), categoryID))
	var left int64
	require.NoError(t, h.db.DB.Model(&models.CleanupRule{}).Count(&left).Error)
	require.Zero(t, left, "deleting a category deletes its rule")
}

func TestSettingsDefaultAndNormalization(t *testing.T) {
	h := newHarness(t)
	settings, err := h.svc.GetSettings(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{DefaultProtectTag}, settings.ProtectTags)

	saved, err := h.svc.SaveSettings(context.Background(), SettingsInput{ProtectTags: []string{" keep ", "KEEP", "", "archive"}})
	require.NoError(t, err)
	require.Equal(t, []string{"keep", "archive"}, saved.ProtectTags)
	again, err := h.svc.SaveSettings(context.Background(), SettingsInput{ProtectTags: []string{"only"}})
	require.NoError(t, err)
	require.Equal(t, []string{"only"}, again.ProtectTags)

	empty, err := h.svc.SaveSettings(context.Background(), SettingsInput{ProtectTags: []string{}})
	require.NoError(t, err)
	require.Empty(t, empty.ProtectTags)
	config, err := h.svc.Config(context.Background())
	require.NoError(t, err)
	require.NotNil(t, config.Settings.ProtectTags)
	require.Empty(t, config.Settings.ProtectTags)
}

func TestGoalReached(t *testing.T) {
	cases := []struct {
		name      string
		condition string
		ratio     *float64
		minutes   *int
		task      *entities.Task
		want      bool
	}{
		{"ratio reached", ConditionAny, ptr(2.0), nil, seeding("a", "", 2.0, 0), true},
		{"ratio not reached", ConditionAny, ptr(2.0), nil, seeding("a", "", 1.99, 9999), false},
		{"time reached", ConditionAny, nil, ptr(60), seeding("a", "", 0, 60), true},
		{"time not reached", ConditionAny, nil, ptr(60), seeding("a", "", 50, 59), false},
		{"any: only ratio", ConditionAny, ptr(2.0), ptr(60), seeding("a", "", 3, 1), true},
		{"any: only time", ConditionAny, ptr(2.0), ptr(60), seeding("a", "", 0.1, 90), true},
		{"any: neither", ConditionAny, ptr(2.0), ptr(60), seeding("a", "", 0.1, 1), false},
		{"all: both", ConditionAll, ptr(2.0), ptr(60), seeding("a", "", 3, 90), true},
		{"all: only ratio", ConditionAll, ptr(2.0), ptr(60), seeding("a", "", 3, 1), false},
		{"all: only time", ConditionAll, ptr(2.0), ptr(60), seeding("a", "", 1, 90), false},
		{"all: single goal", ConditionAll, ptr(2.0), nil, seeding("a", "", 3, 0), true},
		{"unknown seeding time never counts", ConditionAny, nil, ptr(60), &entities.Task{State: "UPLOADING", Ratio: 5}, false},
		{"unknown seeding time blocks all", ConditionAll, ptr(2.0), ptr(60), &entities.Task{State: "UPLOADING", Ratio: 5}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rule := &models.CleanupRule{Condition: tc.condition, MinRatio: tc.ratio, MinSeedMinutes: tc.minutes}
			reason, reached := goalReached(rule, tc.task)
			require.Equal(t, tc.want, reached)
			require.Equal(t, tc.want, reason != "")
		})
	}
}

func TestFormatSeconds(t *testing.T) {
	require.Equal(t, "2d 3h", formatSeconds(2*86400+3*3600+120))
	require.Equal(t, "5h 7m", formatSeconds(5*3600+7*60))
	require.Equal(t, "42m", formatSeconds(42*60))
}

func TestRunActsOnTorrentsThatReachedTheirGoal(t *testing.T) {
	h := newHarness(t)
	moviesID := h.addCategory(t, "Cinema")
	tvID := h.addCategory(t, "Docs")
	h.setRule(t, DefaultScope, RulePatch{Enabled: ptr(true), MinRatio: ptr(2.0), Action: ptr(ActionPause)})
	h.setRule(t, moviesID, RulePatch{Enabled: ptr(true), MinRatio: ptr(1.0), Action: ptr(ActionRemoveWithFiles)})
	h.setRule(t, tvID, RulePatch{Enabled: ptr(false), MinRatio: ptr(1.0), Action: ptr(ActionRemove)})

	paused := seeding("paused", "", 3, 0)
	paused.State = "STOPPED_UPLOAD"
	h.workers.tasks[h.worker.UUID] = []*entities.Task{
		seeding("default-hit", "", 2.5, 0),
		seeding("default-miss", "", 1.5, 0),
		seeding("movie-hit", "cinema", 1.2, 0), // category names match regardless of case
		seeding("movie-miss", "Cinema", 0.5, 0),
		seeding("tv-exempt", "docs", 50, 0), // a disabled category rule exempts the category
		seeding("other-category", "books", 2.1, 0),
		paused,
		{Hash: "downloading", Name: "dl", State: "DOWNLOADING", Ratio: 9, Progress: 10},
	}

	plan, err := h.svc.Run(context.Background())
	require.NoError(t, err)
	require.False(t, plan.DryRun)
	require.ElementsMatch(t, []string{"stop:default-hit,other-category", "delete:movie-hit"}, h.workers.actions())
	for _, call := range h.workers.calls {
		if call.Action == "delete" {
			require.True(t, call.Purge, "remove_with_files deletes the files")
		}
	}
	require.Equal(t, 3, plan.Counts[StatusApplied])
	require.Len(t, h.events.events, 3)
	for _, event := range h.events.events {
		require.Equal(t, constants.EventTypeCleanupTorrentActioned, event.Type)
		require.Equal(t, h.worker.UUID, event.WorkerID)
		require.NotEmpty(t, event.TaskHash)
		require.NotEmpty(t, event.Metadata["reason"])
	}
}

func TestRemoveKeepsFilesUnlessAsked(t *testing.T) {
	h := newHarness(t)
	h.setRule(t, DefaultScope, RulePatch{Enabled: ptr(true), MinSeedMinutes: ptr(30), Action: ptr(ActionRemove)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{seeding("a", "", 0, 45)}

	_, err := h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Len(t, h.workers.calls, 1)
	require.Equal(t, "delete", h.workers.calls[0].Action)
	require.False(t, h.workers.calls[0].Purge)
}

func TestProtectedTorrentsAreNeverRemoved(t *testing.T) {
	h := newHarness(t)
	h.setRule(t, DefaultScope, RulePatch{Enabled: ptr(true), MinRatio: ptr(1.0), Action: ptr(ActionRemoveWithFiles)})

	private := seeding("private", "", 5, 0)
	private.Private = ptr(true)
	unknown := seeding("unknown", "", 5, 0)
	unknown.Private = nil
	h.workers.tasks[h.worker.UUID] = []*entities.Task{
		private, unknown,
		seeding("tagged", "", 5, 0, "Keep"),
		seeding("plain", "", 5, 0),
	}

	plan, err := h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"delete:plain"}, h.workers.actions())
	require.Equal(t, 1, plan.Counts[StatusApplied])
	require.Equal(t, 3, plan.Counts[StatusSkipped])

	details := map[string]string{}
	for _, step := range plan.Workers[0].Torrents {
		details[step.Hash] = step.Detail
	}
	require.Equal(t, "private torrent", details["private"])
	require.Contains(t, details["unknown"], "did not report")
	require.Contains(t, details["tagged"], `"Keep"`)
	require.Empty(t, h.events.events[1:], "skipped torrents record no event")
}

func TestProtectionTagsAreConfigurable(t *testing.T) {
	h := newHarness(t)
	h.setRule(t, DefaultScope, RulePatch{Enabled: ptr(true), MinRatio: ptr(1.0), Action: ptr(ActionRemove)})
	_, err := h.svc.SaveSettings(context.Background(), SettingsInput{ProtectTags: []string{"archive"}})
	require.NoError(t, err)
	h.workers.tasks[h.worker.UUID] = []*entities.Task{seeding("keep-tag", "", 5, 0, "keep"), seeding("archived", "", 5, 0, "archive")}

	_, err = h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"delete:keep-tag"}, h.workers.actions(), "only the configured tags protect")
}

func TestPausingPrivateTorrentsIsAllowedButTagsStillProtect(t *testing.T) {
	h := newHarness(t)
	h.setRule(t, DefaultScope, RulePatch{Enabled: ptr(true), MinRatio: ptr(1.0), Action: ptr(ActionPause)})
	private := seeding("private", "", 5, 0)
	private.Private = ptr(true)
	h.workers.tasks[h.worker.UUID] = []*entities.Task{private, seeding("tagged", "", 5, 0, "keep")}

	_, err := h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"stop:private"}, h.workers.actions())
}

func TestSimulateChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.setRule(t, DefaultScope, RulePatch{Enabled: ptr(true), MinRatio: ptr(1.0), Action: ptr(ActionRemove)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{seeding("a", "", 5, 0), seeding("b", "", 0.1, 0)}

	plan, err := h.svc.Simulate(context.Background(), "")
	require.NoError(t, err)
	require.True(t, plan.DryRun)
	require.Empty(t, h.workers.calls)
	require.Empty(t, h.events.events)
	require.Len(t, plan.Workers[0].Torrents, 1)
	step := plan.Workers[0].Torrents[0]
	require.Equal(t, StatusWouldApply, step.Status)
	require.Equal(t, "a", step.Hash)
	require.Equal(t, ActionRemove, step.Action)
	require.Equal(t, DefaultScope, step.Rule)
	require.Contains(t, step.Reason, "ratio 5.00")

	one, err := h.svc.Simulate(context.Background(), h.worker.UUID.String())
	require.NoError(t, err)
	require.Len(t, one.Workers, 1)
	_, err = h.svc.Simulate(context.Background(), uuid.NewString())
	require.ErrorIs(t, err, pkgerrors.ErrWorkerNotFound)
	_, err = h.svc.Simulate(context.Background(), "nope")
	require.ErrorIs(t, err, pkgerrors.ErrInvalidUUID)
}

func TestRunReportsFailures(t *testing.T) {
	h := newHarness(t)
	h.setRule(t, DefaultScope, RulePatch{Enabled: ptr(true), MinRatio: ptr(1.0), Action: ptr(ActionRemove)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{seeding("a", "", 5, 0)}

	h.workers.bulkFail = map[string]string{h.worker.UUID.String(): "qbittorrent refused"}
	plan, err := h.svc.Run(context.Background())
	require.NoError(t, err)
	step := plan.Workers[0].Torrents[0]
	require.Equal(t, StatusFailed, step.Status)
	require.Equal(t, "qbittorrent refused", step.Detail)
	require.Empty(t, h.events.events, "a failed action records no event")

	h.workers.bulkFail = nil
	h.workers.bulkErr = errors.New("boom")
	plan, err = h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, StatusFailed, plan.Workers[0].Torrents[0].Status)

	h.workers.bulkErr = nil
	h.workers.listErr[h.worker.UUID] = errors.New("worker offline")
	plan, err = h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, "worker offline", plan.Workers[0].Error)
}

func TestRunDoesNotOverlap(t *testing.T) {
	h := newHarness(t)
	h.svc.runMu.Lock()
	_, err := h.svc.Run(context.Background())
	require.ErrorIs(t, err, ErrRoundRunning)
	h.svc.runMu.Unlock()
}

func TestRunWithoutEnabledRulesSkipsListing(t *testing.T) {
	h := newHarness(t)
	h.workers.listErr[h.worker.UUID] = errors.New("must not be listed")
	plan, err := h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Empty(t, plan.Workers[0].Error)
}

func TestRemovedTorrentsAreIgnoredByTheDiskGuard(t *testing.T) {
	h := newHarness(t)
	h.setRule(t, DefaultScope, RulePatch{Enabled: ptr(true), MinRatio: ptr(1.0), Action: ptr(ActionRemove)})
	h.guard(t, 10, 20)
	h.workers.free[h.worker.UUID] = 5 * gb
	h.workers.tasks[h.worker.UUID] = []*entities.Task{seeding("done", "", 5, 0), downloading("dl", "DOWNLOADING")}

	_, err := h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"delete:done", "stop:dl"}, h.workers.actions())
}

func (h *harness) guard(t *testing.T, minGB, resumeGB float64) *DiskGuard {
	t.Helper()
	guard, err := h.svc.SetDiskGuard(context.Background(), h.worker.UUID.String(), DiskGuardPatch{Enabled: ptr(true), MinFreeGB: ptr(minGB), ResumeFreeGB: ptr(resumeGB)})
	require.NoError(t, err)
	return guard
}

func TestDiskGuardValidation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id := h.worker.UUID.String()
	cases := []struct {
		name   string
		worker string
		patch  DiskGuardPatch
		want   error
	}{
		{"no thresholds", id, DiskGuardPatch{Enabled: ptr(true)}, ErrInvalid},
		{"resume equals min", id, DiskGuardPatch{MinFreeGB: ptr(10.0), ResumeFreeGB: ptr(10.0)}, ErrInvalid},
		{"resume below min", id, DiskGuardPatch{MinFreeGB: ptr(10.0), ResumeFreeGB: ptr(5.0)}, ErrInvalid},
		{"negative min", id, DiskGuardPatch{MinFreeGB: ptr(-1.0), ResumeFreeGB: ptr(5.0)}, ErrInvalid},
		{"negative resume", id, DiskGuardPatch{MinFreeGB: ptr(1.0), ResumeFreeGB: ptr(-5.0)}, ErrInvalid},
		{"bad worker id", "nope", DiskGuardPatch{MinFreeGB: ptr(1.0), ResumeFreeGB: ptr(2.0)}, pkgerrors.ErrInvalidUUID},
		{"unknown worker", uuid.NewString(), DiskGuardPatch{MinFreeGB: ptr(1.0), ResumeFreeGB: ptr(2.0)}, pkgerrors.ErrWorkerNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.svc.SetDiskGuard(ctx, tc.worker, tc.patch)
			require.ErrorIs(t, err, tc.want)
		})
	}
	guards, err := h.svc.ListDiskGuards(ctx)
	require.NoError(t, err)
	require.Empty(t, guards)

	guard := h.guard(t, 10, 20)
	require.True(t, guard.Enabled)
	patched, err := h.svc.SetDiskGuard(ctx, id, DiskGuardPatch{Enabled: ptr(false)})
	require.NoError(t, err)
	require.False(t, patched.Enabled)
	require.InDelta(t, 10, patched.MinFreeGB, 0.0001, "unsent fields keep their value")
	_, err = h.svc.SetDiskGuard(ctx, id, DiskGuardPatch{ResumeFreeGB: ptr(8.0)})
	require.ErrorIs(t, err, ErrInvalid, "the merged guard is validated")
	got, err := h.svc.GetDiskGuard(ctx, id)
	require.NoError(t, err)
	require.InDelta(t, 20, got.ResumeFreeGB, 0.0001)
	_, err = h.svc.GetDiskGuard(ctx, uuid.NewString())
	require.ErrorIs(t, err, ErrNotFound)
}

func TestDiskGuardPausesDownloadsAndResumesWithHysteresis(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.guard(t, 10, 20)
	userPaused := downloading("user-paused", "STOPPED_DOWNLOAD")
	h.workers.tasks[h.worker.UUID] = []*entities.Task{
		downloading("a", "DOWNLOADING"), downloading("b", "STALLED_DOWNLOAD"), downloading("forced", "FORCED_DOWNLOAD"),
		userPaused, seeding("seed", "", 0.1, 1), downloading("checking", "CHECKING_DOWNLOAD"),
	}

	// Plenty of space: nothing happens
	h.workers.free[h.worker.UUID] = 50 * gb
	plan, err := h.svc.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, DiskNone, plan.Workers[0].Disk.Decision)
	require.Empty(t, h.workers.calls)

	// Below the minimum: downloads pause, uploads keep running
	h.workers.free[h.worker.UUID] = 5 * gb
	plan, err = h.svc.Run(ctx)
	require.NoError(t, err)
	disk := plan.Workers[0].Disk
	require.Equal(t, DiskPause, disk.Decision)
	require.Equal(t, StatusApplied, disk.Status)
	require.InDelta(t, 5, *disk.FreeGB, 0.0001)
	require.Equal(t, []string{"stop:a,b,forced"}, h.workers.actions())
	guard, err := h.svc.GetDiskGuard(ctx, h.worker.UUID.String())
	require.NoError(t, err)
	require.True(t, guard.Engaged)
	require.Equal(t, 3, guard.PausedCount)
	require.Equal(t, []string{constants.EventTypeCleanupDiskPaused}, h.events.types())

	// Pretend qBittorrent applied it
	for _, task := range h.workers.tasks[h.worker.UUID] {
		if isDownloading(task.State) {
			task.State = "STOPPED_DOWNLOAD"
		}
	}

	// Space recovers but stays under the resume threshold: still paused
	h.workers.calls = nil
	h.workers.free[h.worker.UUID] = 15 * gb
	plan, err = h.svc.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, DiskNone, plan.Workers[0].Disk.Decision)
	require.True(t, plan.Workers[0].Disk.Engaged)
	require.Empty(t, h.workers.calls, "hysteresis keeps the downloads paused")

	// A download added meanwhile is paused too
	h.workers.tasks[h.worker.UUID] = append(h.workers.tasks[h.worker.UUID], downloading("late", "DOWNLOADING"))
	plan, err = h.svc.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, DiskPause, plan.Workers[0].Disk.Decision)
	require.Equal(t, []string{"stop:late"}, h.workers.actions())
	h.workers.tasks[h.worker.UUID][len(h.workers.tasks[h.worker.UUID])-1].State = "STOPPED_DOWNLOAD"

	// Above the resume threshold: only what the guard paused resumes
	h.workers.calls = nil
	h.workers.free[h.worker.UUID] = 25 * gb
	plan, err = h.svc.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, DiskResume, plan.Workers[0].Disk.Decision)
	require.Equal(t, StatusApplied, plan.Workers[0].Disk.Status)
	require.ElementsMatch(t, []string{"start:a,b,late", "force_resume:forced"}, h.workers.actions())
	guard, err = h.svc.GetDiskGuard(ctx, h.worker.UUID.String())
	require.NoError(t, err)
	require.False(t, guard.Engaged)
	require.Zero(t, guard.PausedCount)
	require.Equal(t, constants.EventTypeCleanupDiskResumed, h.events.types()[len(h.events.types())-1])
	for _, call := range h.workers.calls {
		require.NotContains(t, call.Hashes, "user-paused", "a torrent the user paused stays paused")
	}
}

func TestDiskGuardSimulationChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.guard(t, 10, 20)
	h.workers.tasks[h.worker.UUID] = []*entities.Task{downloading("a", "DOWNLOADING")}
	h.workers.free[h.worker.UUID] = 1 * gb

	plan, err := h.svc.Simulate(context.Background(), "")
	require.NoError(t, err)
	disk := plan.Workers[0].Disk
	require.Equal(t, DiskPause, disk.Decision)
	require.Equal(t, StatusWouldApply, disk.Status)
	require.Equal(t, []string{"dl a"}, disk.Torrents)
	require.Empty(t, h.workers.calls)
	require.Empty(t, h.events.events)
	guard, err := h.svc.GetDiskGuard(context.Background(), h.worker.UUID.String())
	require.NoError(t, err)
	require.False(t, guard.Engaged)
}

func TestDiskGuardEngagesEvenWithoutDownloadsToPause(t *testing.T) {
	h := newHarness(t)
	h.guard(t, 10, 20)
	h.workers.tasks[h.worker.UUID] = []*entities.Task{seeding("a", "", 0.1, 1)}
	h.workers.free[h.worker.UUID] = 1 * gb

	plan, err := h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, StatusApplied, plan.Workers[0].Disk.Status)
	require.Empty(t, h.workers.calls)
	require.Equal(t, []string{constants.EventTypeCleanupDiskPaused}, h.events.types(), "the user is warned")

	plan, err = h.svc.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, DiskNone, plan.Workers[0].Disk.Decision)
	require.Len(t, h.events.events, 1, "no repeated warning while nothing changes")
}

func TestDiskGuardFailures(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.guard(t, 10, 20)
	h.workers.tasks[h.worker.UUID] = []*entities.Task{downloading("a", "DOWNLOADING")}

	h.workers.freeErr = errors.New("no probe")
	plan, err := h.svc.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, DiskUnreadable, plan.Workers[0].Disk.Decision)
	require.Equal(t, StatusFailed, plan.Workers[0].Disk.Status)
	require.Empty(t, h.workers.calls, "an unreadable disk never pauses anything")

	h.workers.freeErr = nil
	h.workers.free[h.worker.UUID] = 1 * gb
	h.workers.bulkErr = errors.New("boom")
	plan, err = h.svc.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, StatusFailed, plan.Workers[0].Disk.Status)
	guard, err := h.svc.GetDiskGuard(ctx, h.worker.UUID.String())
	require.NoError(t, err)
	require.False(t, guard.Engaged, "the state is rolled back when nothing was paused")
	require.Zero(t, guard.PausedCount)
	require.Empty(t, h.events.events)

	// The next round retries
	h.workers.bulkErr = nil
	plan, err = h.svc.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, StatusApplied, plan.Workers[0].Disk.Status)
}

func TestResumeFailureKeepsTheGuardEngaged(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.guard(t, 10, 20)
	task := downloading("a", "DOWNLOADING")
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}
	h.workers.free[h.worker.UUID] = 1 * gb
	_, err := h.svc.Run(ctx)
	require.NoError(t, err)
	task.State = "STOPPED_DOWNLOAD"

	h.workers.free[h.worker.UUID] = 30 * gb
	h.workers.bulkErr = errors.New("boom")
	plan, err := h.svc.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, StatusFailed, plan.Workers[0].Disk.Status)
	guard, err := h.svc.GetDiskGuard(ctx, h.worker.UUID.String())
	require.NoError(t, err)
	require.True(t, guard.Engaged)

	h.workers.bulkErr = nil
	plan, err = h.svc.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, StatusApplied, plan.Workers[0].Disk.Status)
}

func TestDisablingAnEngagedGuardReleasesIt(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.guard(t, 10, 20)
	task := downloading("a", "DOWNLOADING")
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}
	h.workers.free[h.worker.UUID] = 1 * gb
	_, err := h.svc.Run(ctx)
	require.NoError(t, err)
	task.State = "STOPPED_DOWNLOAD"
	h.workers.calls = nil

	_, err = h.svc.SetDiskGuard(ctx, h.worker.UUID.String(), DiskGuardPatch{Enabled: ptr(false)})
	require.NoError(t, err)
	plan, err := h.svc.Run(ctx)
	require.NoError(t, err)
	require.Equal(t, DiskResume, plan.Workers[0].Disk.Decision)
	require.Equal(t, []string{"start:a"}, h.workers.actions())
	guard, err := h.svc.GetDiskGuard(ctx, h.worker.UUID.String())
	require.NoError(t, err)
	require.False(t, guard.Engaged)

	// Disabled and released: the round no longer looks at the worker's disk
	plan, err = h.svc.Run(ctx)
	require.NoError(t, err)
	require.Nil(t, plan.Workers[0].Disk)
}

func TestDeletingAnEngagedGuardResumesDownloads(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.guard(t, 10, 20)
	task := downloading("a", "DOWNLOADING")
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}
	h.workers.free[h.worker.UUID] = 1 * gb
	_, err := h.svc.Run(ctx)
	require.NoError(t, err)
	task.State = "STOPPED_DOWNLOAD"
	h.workers.calls = nil

	h.workers.bulkErr = errors.New("boom")
	require.Error(t, h.svc.DeleteDiskGuard(ctx, h.worker.UUID.String()))
	_, err = h.svc.GetDiskGuard(ctx, h.worker.UUID.String())
	require.NoError(t, err, "the guard stays while the downloads could not be resumed")

	h.workers.bulkErr = nil
	require.NoError(t, h.svc.DeleteDiskGuard(ctx, h.worker.UUID.String()))
	require.Equal(t, []string{"start:a"}, h.workers.actions())
	_, err = h.svc.GetDiskGuard(ctx, h.worker.UUID.String())
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorIs(t, h.svc.DeleteDiskGuard(ctx, h.worker.UUID.String()), ErrNotFound)
	require.ErrorIs(t, h.svc.DeleteDiskGuard(ctx, "nope"), pkgerrors.ErrInvalidUUID)
}

func TestDeletingAWorkerDeletesItsGuard(t *testing.T) {
	h := newHarness(t)
	h.guard(t, 10, 20)
	require.NoError(t, h.db.DB.Where("uuid = ?", h.worker.UUID).Delete(&models.Worker{}).Error)
	guards, err := h.svc.ListDiskGuards(context.Background())
	require.NoError(t, err)
	require.Empty(t, guards)
}

func TestConfigListsEverything(t *testing.T) {
	h := newHarness(t)
	h.setRule(t, DefaultScope, RulePatch{MinRatio: ptr(1.0), Action: ptr(ActionPause)})
	h.guard(t, 10, 20)
	config, err := h.svc.Config(context.Background())
	require.NoError(t, err)
	require.Len(t, config.Rules, 1)
	require.Len(t, config.DiskGuards, 1)
	require.Equal(t, []string{DefaultProtectTag}, config.Settings.ProtectTags)
}

func TestNewServiceClampsTheInterval(t *testing.T) {
	h := newHarness(t)
	s := newService(cleanuprepo.NewRepository(h.db), h.workers, h.categories, h.events, time.Second)
	require.Equal(t, minInterval, s.interval)
}

func TestStartRunsRoundsUntilCancelled(t *testing.T) {
	h := newHarness(t)
	h.setRule(t, DefaultScope, RulePatch{Enabled: ptr(true), MinRatio: ptr(1.0), Action: ptr(ActionPause)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{seeding("a", "", 5, 0)}
	h.svc.interval = 10 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	h.svc.Start(ctx)
	require.Eventually(t, func() bool { return len(h.workers.actions()) > 0 }, 2*time.Second, 5*time.Millisecond)
	cancel()
}
