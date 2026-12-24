package cleanup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/stretchr/testify/require"
)

var issueNow = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func (h *harness) enableIssues(t *testing.T, patch IssueSettingsPatch) {
	t.Helper()
	if patch.Enabled == nil {
		patch.Enabled = ptr(true)
	}
	_, err := h.svc.SaveIssueSettings(context.Background(), patch)
	require.NoError(t, err)
	h.svc.now = func() time.Time { return issueNow }
}

func (h *harness) run(t *testing.T) *Plan {
	t.Helper()
	plan, err := h.svc.Run(context.Background())
	require.NoError(t, err)
	return plan
}

func (h *harness) issues(t *testing.T, reason string) []Issue {
	t.Helper()
	list, err := h.svc.ListIssues(context.Background(), "", reason)
	require.NoError(t, err)
	return list.Issues
}

func stalledTorrent(hash string, idle time.Duration, tags ...string) *entities.Task {
	last := issueNow.Add(-idle)
	return &entities.Task{
		Hash: hash, Name: "stuck " + hash, State: "STALLED_DOWNLOAD", Progress: 40, CreatedAt: issueNow.Add(-30 * 24 * time.Hour),
		LastActivity: &last, Tags: tags, Pairs: entities.TaskPairs{Seeders: 1, SwarmSeeders: 4},
	}
}

func deadTorrent(hash, state string) *entities.Task {
	return &entities.Task{Hash: hash, Name: "dead " + hash, State: state, Progress: 10, CreatedAt: issueNow.Add(-time.Hour), Private: ptr(false)}
}

func trackerList(status int, message string) []*entities.TaskTracker {
	return []*entities.TaskTracker{
		{URL: "** [DHT] **", Status: 0},
		{URL: "https://tracker.example/announce", Status: status, Message: message},
	}
}

func TestDetectorIsOffByDefault(t *testing.T) {
	h := newHarness(t)
	h.svc.now = func() time.Time { return issueNow }
	h.workers.tasks[h.worker.UUID] = []*entities.Task{stalledTorrent("a", 10*24*time.Hour), deadTorrent("b", "MISSING_FILES")}

	plan := h.run(t)

	require.Empty(t, h.workers.actions(), "a disabled detector never touches a worker")
	require.Empty(t, plan.Workers[0].Issues)
	require.Empty(t, h.issues(t, ""))
	settings, err := h.svc.GetIssueSettings(context.Background())
	require.NoError(t, err)
	require.False(t, settings.Enabled)
	require.True(t, settings.AutoTag)
	require.Equal(t, DefaultStalledDays, settings.StalledDays)
}

func TestStalledNeedsNoProgressForTheThreshold(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{StalledDays: ptr(3)})
	running := stalledTorrent("running", 10*24*time.Hour)
	running.Network.Download.Speed = 50_000
	h.workers.tasks[h.worker.UUID] = []*entities.Task{
		stalledTorrent("old", 4*24*time.Hour),
		stalledTorrent("recent", 24*time.Hour),
		running,
		{Hash: "queued", Name: "queued", State: "QUEUED_DOWNLOAD", Progress: 5, CreatedAt: issueNow.Add(-30 * 24 * time.Hour)},
		{Hash: "done", Name: "done", State: "STALLED_UPLOAD", Progress: 100, CreatedAt: issueNow.Add(-30 * 24 * time.Hour)},
	}

	plan := h.run(t)

	issues := h.issues(t, ReasonStalled)
	require.Len(t, issues, 1)
	require.Equal(t, "old", issues[0].Hash)
	require.Equal(t, issueNow.Add(-4*24*time.Hour), issues[0].Since)
	require.Contains(t, issues[0].Detail, "no progress since")
	require.Equal(t, []string{ActionReannounce, ActionReinforce, ActionRecheck, ActionRemove}, issues[0].Suggested)
	require.Equal(t, []string{"add_tags:old"}, h.workers.actions())
	require.Len(t, plan.Workers[0].Issues, 1)
	require.Equal(t, StepTag, plan.Workers[0].Issues[0].Kind)
	require.Equal(t, StatusApplied, plan.Workers[0].Issues[0].Status)
	require.Equal(t, []string{constants.EventTypeCleanupIssuesDetected}, h.events.types())
	require.Equal(t, 1, h.events.events[0].Metadata["count"])
}

func TestStalledWithoutActivityUsesTheTimeItWasAdded(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	task := stalledTorrent("old", 0)
	task.LastActivity = nil
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}

	h.run(t)

	require.Len(t, h.issues(t, ReasonStalled), 1)
}

func TestMissingFilesAreReportedAtOnce(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{deadTorrent("a", "MISSING_FILES"), deadTorrent("b", "ERROR"), deadTorrent("c", "PAUSED_DOWNLOAD")}

	h.run(t)

	issues := h.issues(t, ReasonMissingFiles)
	require.Len(t, issues, 2)
	require.Equal(t, "missing_files", issues[0].Reason)
	require.Equal(t, "issue:missing_files", issues[0].Tag)
	require.Equal(t, []string{"add_tags:a,b"}, h.workers.actions())
}

func TestNoSourcesCountsFromTheFirstRoundThatSawIt(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{NoSourcesDays: ptr(2)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{
		{Hash: "lonely", Name: "lonely", State: "STALLED_DOWNLOAD", Progress: 10, CreatedAt: issueNow.Add(-30 * 24 * time.Hour), Network: entities.TaskNetwork{Download: entities.TaskDownload{Speed: 0}}, LastActivity: ptr(issueNow)},
		{Hash: "seeded", Name: "seeded", State: "STALLED_DOWNLOAD", Progress: 10, CreatedAt: issueNow, LastActivity: ptr(issueNow), Pairs: entities.TaskPairs{SwarmSeeders: 3}},
		{Hash: "unknown", Name: "unknown", State: "STALLED_DOWNLOAD", Progress: 10, CreatedAt: issueNow, LastActivity: ptr(issueNow), Pairs: entities.TaskPairs{SwarmSeeders: -1, Leechers: 2}},
	}

	h.run(t)
	require.Empty(t, h.issues(t, ""), "one round is not enough")
	require.Empty(t, h.workers.actions())

	h.svc.now = func() time.Time { return issueNow.Add(47 * time.Hour) }
	h.run(t)
	require.Empty(t, h.issues(t, ""))

	h.svc.now = func() time.Time { return issueNow.Add(49 * time.Hour) }
	h.run(t)
	issues := h.issues(t, ReasonNoSources)
	require.Len(t, issues, 1)
	require.Equal(t, "lonely", issues[0].Hash)
	require.Equal(t, issueNow, issues[0].Since)
	require.Equal(t, []string{"add_tags:lonely"}, h.workers.actions())
}

func TestNoSourcesStartsOverWhenSourcesReturn(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{NoSourcesDays: ptr(1)})
	task := &entities.Task{Hash: "a", Name: "a", State: "STALLED_DOWNLOAD", Progress: 10, CreatedAt: issueNow, LastActivity: ptr(issueNow)}
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}
	h.run(t)

	task.Pairs.Seeders = 1
	h.svc.now = func() time.Time { return issueNow.Add(20 * time.Hour) }
	h.run(t)
	task.Pairs.Seeders = 0
	h.svc.now = func() time.Time { return issueNow.Add(30 * time.Hour) }
	h.run(t)

	require.Empty(t, h.issues(t, ""), "the day is counted from the second sighting")
}

func TestUnregisteredReadsTheLiveTrackerList(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{UnregisteredHours: ptr(1)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{
		{Hash: "gone", Name: "gone", State: "STALLED_UPLOAD", Progress: 100, Private: ptr(true)},
		{Hash: "fine", Name: "fine", State: "STALLED_UPLOAD", Progress: 100},
		{Hash: "mixed", Name: "mixed", State: "STALLED_DOWNLOAD", Progress: 50, Pairs: entities.TaskPairs{Seeders: 1}},
		{Hash: "uploading", Name: "uploading", State: "UPLOADING", Progress: 100},
	}
	h.workers.trackers = map[string][]*entities.TaskTracker{
		"gone":      trackerList(4, "Unregistered torrent"),
		"fine":      trackerList(2, ""),
		"uploading": trackerList(4, "Unregistered torrent"),
		"mixed":     append(trackerList(4, "Torrent not found"), &entities.TaskTracker{URL: "udp://other.example:80", Status: 2}),
	}

	h.run(t)
	require.Empty(t, h.issues(t, ""), "the tracker has to keep saying it for the grace period")

	h.svc.now = func() time.Time { return issueNow.Add(2 * time.Hour) }
	h.run(t)

	issues := h.issues(t, ReasonUnregistered)
	require.Len(t, issues, 1)
	require.Equal(t, "gone", issues[0].Hash)
	require.Equal(t, "tracker.example: Unregistered torrent", issues[0].Detail)
	require.Equal(t, []string{ActionRemove, ActionReannounce}, issues[0].Suggested)
}

func TestUnregisteredKeepsItsVerdictWhenTheTrackerListCannotBeRead(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{UnregisteredHours: ptr(0)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{{Hash: "gone", Name: "gone", State: "STALLED_UPLOAD", Progress: 100}}
	h.workers.trackers = map[string][]*entities.TaskTracker{"gone": trackerList(4, "Unregistered torrent")}
	h.run(t)
	require.Len(t, h.issues(t, ""), 1)

	h.workers.trackerErr = map[string]error{"gone": errors.New("timeout")}
	h.run(t)
	require.Len(t, h.issues(t, ""), 1, "an unreadable tracker list is not a recovery")

	h.workers.trackerErr = nil
	h.workers.trackers["gone"] = trackerList(2, "")
	h.run(t)
	require.Empty(t, h.issues(t, ""))
}

func TestIssueTagIsRemovedWhenTheIssueIsGone(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	task := deadTorrent("a", "MISSING_FILES")
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}
	h.run(t)
	require.Len(t, h.issues(t, ""), 1)

	// qBittorrent now reports the tag, and the user fixed the files
	task.Tags = []string{"movies", "issue:missing_files"}
	task.State = "UPLOADING"
	task.Progress = 100
	plan := h.run(t)

	require.Empty(t, h.issues(t, ""))
	require.Equal(t, []string{"issue:missing_files"}, h.workers.removedTags["a"], "only the issue tag goes")
	require.Equal(t, StepUntag, plan.Workers[0].Issues[0].Kind)
	require.Equal(t, ReasonMissingFiles, plan.Workers[0].Issues[0].Reason)
	require.Equal(t, []string{"add_tags:a"}, h.workers.actions(), "no second tagging")
}

func TestAlreadyTaggedTorrentsAreNotTaggedAgain(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{func() *entities.Task {
		task := deadTorrent("a", "MISSING_FILES")
		task.Tags = []string{"issue:missing_files"}
		return task
	}()}

	plan := h.run(t)

	require.Empty(t, h.workers.actions())
	require.Empty(t, plan.Workers[0].Issues)
	require.Len(t, h.issues(t, ""), 1)
}

func TestAutoTagOffLeavesTagsAlone(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{AutoTag: ptr(false)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{deadTorrent("a", "MISSING_FILES")}

	h.run(t)

	require.Empty(t, h.workers.actions())
	require.Len(t, h.issues(t, ""), 1, "the issue is still listed")
}

func TestDisablingTheDetectorClearsTagsAndIssues(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	task := deadTorrent("a", "MISSING_FILES")
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}
	h.run(t)
	task.Tags = []string{"issue:missing_files"}

	h.enableIssues(t, IssueSettingsPatch{Enabled: ptr(false)})
	h.run(t)

	require.Empty(t, h.issues(t, ""))
	require.Equal(t, []string{"issue:missing_files"}, h.workers.removedTags["a"])
}

func TestSimulationChangesNothing(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{MissingFilesAction: ptr(ActionRecheck)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{deadTorrent("a", "MISSING_FILES")}

	plan, err := h.svc.Simulate(context.Background(), "")
	require.NoError(t, err)

	require.True(t, plan.DryRun)
	require.Empty(t, h.workers.actions())
	require.Empty(t, h.workers.removedTags)
	require.Empty(t, h.events.types())
	var kinds []string
	for _, step := range plan.Workers[0].Issues {
		require.Equal(t, StatusWouldApply, step.Status)
		kinds = append(kinds, step.Kind+":"+step.Action)
	}
	require.ElementsMatch(t, []string{"tag:", "action:recheck"}, kinds)
	rows, err := h.svc.repo.ListIssues(context.Background())
	require.NoError(t, err)
	require.Empty(t, rows)
}

func TestActionRuleRunsOncePerIssue(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{MissingFilesAction: ptr(ActionRecheck), AutoTag: ptr(false)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{deadTorrent("a", "MISSING_FILES")}

	plan := h.run(t)
	require.Equal(t, []string{"force_recheck:a"}, h.workers.actions())
	require.Equal(t, StatusApplied, plan.Workers[0].Issues[0].Status)
	require.Contains(t, h.events.types(), constants.EventTypeCleanupTorrentActioned)
	require.Equal(t, "issue:missing_files", h.events.events[0].Metadata["rule"])

	h.run(t)
	require.Equal(t, []string{"force_recheck:a"}, h.workers.actions(), "the second round leaves it alone")
	issues := h.issues(t, "")
	require.NotNil(t, issues[0].ActionedAt)
}

func TestActionRuleRespectsProtection(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{
		MissingFilesAction: ptr(ActionRemove), UnregisteredAction: ptr(ActionPause), UnregisteredHours: ptr(0), AutoTag: ptr(false),
	})
	kept := deadTorrent("kept", "MISSING_FILES")
	kept.Tags = []string{"Keep"}
	private := deadTorrent("private", "MISSING_FILES")
	private.Private = ptr(true)
	unknown := deadTorrent("unknown", "MISSING_FILES")
	unknown.Private = nil
	public := deadTorrent("public", "MISSING_FILES")
	h.workers.tasks[h.worker.UUID] = []*entities.Task{kept, private, unknown, public}

	plan := h.run(t)

	require.Equal(t, []string{"delete:public"}, h.workers.actions())
	skipped := map[string]string{}
	for _, step := range plan.Workers[0].Issues {
		if step.Status == StatusSkipped {
			skipped[step.Hash] = step.Detail
		}
	}
	require.Contains(t, skipped["kept"], "protected by the tag")
	require.Equal(t, "private torrent", skipped["private"])
	require.Contains(t, skipped["unknown"], "did not report")
}

func TestActionRulePauseIgnoresPrivacy(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{StalledAction: ptr(ActionPause), AutoTag: ptr(false)})
	task := stalledTorrent("a", 9*24*time.Hour)
	task.Private = ptr(true)
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}

	h.run(t)

	require.Equal(t, []string{"stop:a"}, h.workers.actions())
}

func TestEachReasonRunsItsOwnActionOnce(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{StalledAction: ptr(ActionRecheck), NoSourcesAction: ptr(ActionRemoveWithFiles), NoSourcesDays: ptr(1), StalledDays: ptr(1), AutoTag: ptr(false)})
	task := stalledTorrent("a", 9*24*time.Hour)
	task.Pairs = entities.TaskPairs{}
	task.Private = ptr(false)
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}
	h.run(t)
	h.svc.now = func() time.Time { return issueNow.Add(48 * time.Hour) }

	h.run(t)

	require.Equal(t, []string{"force_recheck:a", "delete:a"}, h.workers.actions())
	require.True(t, h.workers.calls[1].Purge)
}

func TestActionFailureIsReportedAndRetried(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{MissingFilesAction: ptr(ActionRecheck), AutoTag: ptr(false)})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{deadTorrent("a", "MISSING_FILES")}
	h.workers.bulkErr = errors.New("worker refused")

	plan := h.run(t)
	require.Equal(t, StatusFailed, plan.Workers[0].Issues[0].Status)
	require.Contains(t, plan.Workers[0].Issues[0].Detail, "worker refused")

	h.workers.bulkErr = nil
	h.run(t)
	require.Equal(t, []string{"force_recheck:a"}, h.workers.actions())
}

func TestTaggingFailureIsRetriedNextRound(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{deadTorrent("a", "MISSING_FILES")}
	h.workers.bulkFail = map[string]string{h.worker.UUID.String(): "tag refused"}

	plan := h.run(t)
	require.Equal(t, StatusFailed, plan.Workers[0].Issues[0].Status)

	h.workers.bulkFail = nil
	plan = h.run(t)
	require.Equal(t, StatusApplied, plan.Workers[0].Issues[0].Status)
}

func TestUnreachableWorkerKeepsItsIssues(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{deadTorrent("a", "MISSING_FILES")}
	h.run(t)

	h.workers.listErr[h.worker.UUID] = errors.New("offline")
	plan := h.run(t)

	require.Equal(t, "offline", plan.Workers[0].Error)
	require.Len(t, h.issues(t, ""), 1)
}

func TestIssuesGoWithTheirWorker(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{deadTorrent("a", "MISSING_FILES")}
	h.run(t)

	require.NoError(t, h.db.DB.Delete(&models.Worker{}, "uuid = ?", h.worker.UUID).Error)

	rows, err := h.svc.repo.ListIssues(context.Background())
	require.NoError(t, err)
	require.Empty(t, rows, "foreign keys are enforced, so deleting the worker has to take its issues")
}

func TestListIssuesFiltersAndNamesTheWorker(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	h.workers.tasks[h.worker.UUID] = []*entities.Task{deadTorrent("a", "MISSING_FILES"), stalledTorrent("b", 9*24*time.Hour)}
	h.run(t)

	all, err := h.svc.ListIssues(context.Background(), "", "")
	require.NoError(t, err)
	require.True(t, all.Enabled)
	require.Equal(t, map[string]int{ReasonMissingFiles: 1, ReasonStalled: 1}, all.Counts)
	require.Equal(t, "seedbox", all.Issues[0].WorkerName)

	byWorker, err := h.svc.ListIssues(context.Background(), h.worker.UUID.String(), ReasonStalled)
	require.NoError(t, err)
	require.Len(t, byWorker.Issues, 1)

	other, err := h.svc.ListIssues(context.Background(), "8f6c0c5e-7d43-4a39-9d38-0b4a5a6a3f10", "")
	require.NoError(t, err)
	require.Empty(t, other.Issues)

	_, err = h.svc.ListIssues(context.Background(), "", "bogus")
	require.ErrorIs(t, err, ErrInvalid)
	_, err = h.svc.ListIssues(context.Background(), "nope", "")
	require.Error(t, err)
}

func TestSaveIssueSettingsValidatesAndPatches(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	for name, patch := range map[string]IssueSettingsPatch{
		"stalled days low":     {StalledDays: ptr(0)},
		"stalled days high":    {StalledDays: ptr(366)},
		"no sources days":      {NoSourcesDays: ptr(0)},
		"unregistered hours":   {UnregisteredHours: ptr(-1)},
		"unregistered too big": {UnregisteredHours: ptr(721)},
		"action":               {StalledAction: ptr("explode")},
		"another action":       {NoSourcesAction: ptr("")},
	} {
		_, err := h.svc.SaveIssueSettings(ctx, patch)
		require.ErrorIs(t, err, ErrInvalid, name)
	}
	stored, err := h.svc.repo.GetIssueSettings(ctx)
	require.NoError(t, err)
	require.Nil(t, stored, "nothing is stored by a rejected patch")

	saved, err := h.svc.SaveIssueSettings(ctx, IssueSettingsPatch{Enabled: ptr(true), UnregisteredHours: ptr(0), StalledAction: ptr(" recheck ")})
	require.NoError(t, err)
	require.True(t, saved.Enabled)
	require.Equal(t, 0, saved.UnregisteredHours)
	require.Equal(t, ActionRecheck, saved.StalledAction)
	require.Equal(t, DefaultStalledDays, saved.StalledDays, "a new row starts from the defaults")

	saved, err = h.svc.SaveIssueSettings(ctx, IssueSettingsPatch{AutoTag: ptr(false)})
	require.NoError(t, err)
	require.False(t, saved.AutoTag)
	require.True(t, saved.Enabled, "fields that were not sent keep their value")
	require.Equal(t, ActionRecheck, saved.StalledAction)

	config, err := h.svc.Config(ctx)
	require.NoError(t, err)
	require.Equal(t, *saved, config.Issues)
}

func TestUnregisteredDetail(t *testing.T) {
	cases := []struct {
		name     string
		trackers []*entities.TaskTracker
		want     string
	}{
		{"no trackers", nil, ""},
		{"only dht", []*entities.TaskTracker{{URL: "** [DHT] **", Status: 4, Message: "unregistered"}}, ""},
		{"unregistered", trackerList(4, "Unregistered torrent"), "tracker.example: Unregistered torrent"},
		{"not registered", trackerList(4, "Torrent is not registered with this tracker"), "tracker.example: Torrent is not registered with this tracker"},
		{"does not exist", trackerList(4, "Torrent does not exist"), "tracker.example: Torrent does not exist"},
		{"another error", trackerList(4, "connection timed out"), ""},
		{"working tracker", trackerList(2, "Unregistered torrent"), ""},
		{"not contacted", trackerList(1, ""), ""},
		{"another one works", append(trackerList(4, "unregistered"), &entities.TaskTracker{URL: "udp://b.example:6969", Status: 2}), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			detail, found := unregisteredDetail(tc.trackers)
			require.Equal(t, tc.want, detail)
			require.Equal(t, tc.want != "", found)
		})
	}
}

func TestDetectLocalIgnoresIdleStates(t *testing.T) {
	settings := defaultIssueSettings()
	for _, state := range []string{"PAUSED_DOWNLOAD", "STOPPED_DOWNLOAD", "QUEUED_DOWNLOAD", "CHECKING_DOWNLOAD", "MOVING", "UPLOADING"} {
		task := deadTorrent("a", state)
		task.CreatedAt = issueNow.Add(-90 * 24 * time.Hour)
		require.Empty(t, detectLocal(task, settings, issueNow), strings.ToLower(state))
	}
}

func TestPlanIssuesAreNeverNull(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	healthy := stalledTorrent("a", time.Hour)
	h.workers.tasks[h.worker.UUID] = []*entities.Task{healthy}

	plan := h.run(t)

	raw, err := json.Marshal(plan.Workers[0])
	require.NoError(t, err)
	require.Contains(t, string(raw), `"issues":[]`, "the UI reads the length of the list")
}

func TestOneIssueTagComesOffWithoutRewritingTheOthers(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	task := deadTorrent("a", "MISSING_FILES")
	task.Tags = []string{"movies", "issue:stalled", "issue:missing_files", "added-by-user"}
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}

	h.run(t)

	require.Equal(t, []string{"issue:stalled"}, h.workers.removedTags["a"], "only the tag of the reason that is gone")
}

func TestTwoReasonsKeepTwoTags(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{StalledDays: ptr(1), NoSourcesDays: ptr(1)})
	task := stalledTorrent("a", 2*24*time.Hour)
	task.Pairs = entities.TaskPairs{}
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}

	h.run(t)
	h.svc.now = func() time.Time { return issueNow.Add(25 * time.Hour) }
	h.run(t)

	require.Len(t, h.issues(t, ""), 2, "stalled and without sources")
	require.Empty(t, h.workers.removedTags, "the second reason does not push the first one out")
	for _, reason := range Reasons {
		require.NotContains(t, IssueTag(reason), "::", "a scoped tag would drop all but one reason")
	}
}

func TestTagThatCannotComeOffIsRetriedAfterTheDetectorIsOff(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{})
	task := deadTorrent("a", "MISSING_FILES")
	h.workers.tasks[h.worker.UUID] = []*entities.Task{task}
	h.run(t)
	task.Tags = []string{"issue:missing_files"}

	h.enableIssues(t, IssueSettingsPatch{Enabled: ptr(false)})
	h.workers.removeErr = errors.New("worker offline")
	plan := h.run(t)
	require.Equal(t, StatusFailed, plan.Workers[0].Issues[0].Status)
	require.Equal(t, StepUntag, plan.Workers[0].Issues[0].Kind)
	require.Empty(t, h.issues(t, ""), "the leftover row is no issue")

	h.workers.removeErr = nil
	plan = h.run(t)
	require.Equal(t, StatusApplied, plan.Workers[0].Issues[0].Status)
	require.Equal(t, []string{"issue:missing_files"}, h.workers.removedTags["a"])

	task.Tags = nil
	h.workers.removedTags = nil
	h.run(t)
	require.Empty(t, h.workers.removedTags, "nothing left to retry")
}

func TestChunkThatWorkedIsNotReportedAsFailed(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{MissingFilesAction: ptr(ActionRecheck), AutoTag: ptr(false)})
	var tasks []*entities.Task
	for i := 0; i <= bulkChunk; i++ {
		tasks = append(tasks, deadTorrent(fmt.Sprintf("h%04d", i), "MISSING_FILES"))
	}
	h.workers.tasks[h.worker.UUID] = tasks
	h.workers.failBulkCall = 2

	plan := h.run(t)

	failed := 0
	for _, step := range plan.Workers[0].Issues {
		if step.Status == StatusFailed {
			failed++
			require.Contains(t, step.Detail, "bulk call refused")
		}
	}
	require.Equal(t, 1, failed, "only the chunk that failed")
	actioned := 0
	for _, issue := range h.issues(t, "") {
		if issue.ActionedAt != nil {
			actioned++
		}
	}
	require.Equal(t, bulkChunk, actioned, "the first chunk is done for good")

	h.workers.failBulkCall = 0
	h.workers.calls = nil
	h.run(t)
	require.Len(t, h.workers.calls, 1)
	require.Len(t, h.workers.calls[0].Hashes, 1, "only the failed torrent runs again")
}

func TestTrackerLookupsTakeTurnsWhenThereAreTooMany(t *testing.T) {
	h := newHarness(t)
	h.enableIssues(t, IssueSettingsPatch{AutoTag: ptr(false)})
	var tasks []*entities.Task
	for i := 0; i <= maxTrackerLookups; i++ {
		hash := fmt.Sprintf("h%04d", i)
		task := deadTorrent(hash, "STALLED_DOWNLOAD")
		task.Pairs.Seeders = 1
		tasks = append(tasks, task)
		h.workers.trackers = map[string][]*entities.TaskTracker{}
	}
	h.workers.tasks[h.worker.UUID] = tasks
	last := fmt.Sprintf("h%04d", maxTrackerLookups)

	h.run(t)
	require.Zero(t, h.workers.trackerReads[last], "the first window leaves the last one out")

	h.run(t)
	require.Equal(t, 1, h.workers.trackerReads[last], "it gets its turn in the next round")
}

func TestSimulationDoesNotMoveTheLookupWindow(t *testing.T) {
	s := &Service{}
	worker := uuid.New()

	require.Equal(t, 0, s.trackerWindowStart(worker, 700, true))
	require.Equal(t, 0, s.trackerWindowStart(worker, 700, true))
	require.Equal(t, 0, s.trackerWindowStart(worker, 700, false))
	require.Equal(t, maxTrackerLookups, s.trackerWindowStart(worker, 700, false))
	require.Equal(t, 300, s.trackerWindowStart(worker, 700, false), "it wraps around")
}
