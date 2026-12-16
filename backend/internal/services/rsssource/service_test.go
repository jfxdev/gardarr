package rsssource

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/infra/database"
	"github.com/jfxdev/gardarr/internal/models"
	repo "github.com/jfxdev/gardarr/internal/repository/rsssource"
	"github.com/jfxdev/gardarr/internal/schemas"
	cryptoService "github.com/jfxdev/gardarr/internal/services/crypto"
	"github.com/jfxdev/gardarr/internal/services/rsssource/reader"
)

const (
	testKey     = "MTIzNDU2Nzg5MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTI="
	testFeed    = "feed/1"
	testMagnet  = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=x"
	testItemOne = "item-1"
)

type fakeReader struct {
	mu        sync.Mutex
	items     map[string]reader.Item
	triggered []string
	// labelled maps a variant stream to the items marked with it.
	labelled map[string][]string
	variants []reader.TriggerVariant
	lastCfg  reader.Config
}

func (f *fakeReader) ListTriggerVariants(_ context.Context, trigger string) ([]reader.TriggerVariant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]reader.TriggerVariant{{Stream: trigger}}, f.variants...), nil
}

func (f *fakeReader) Test(context.Context) error { return nil }

func (f *fakeReader) ListFeeds(context.Context) ([]reader.Feed, error) {
	return []reader.Feed{{ID: testFeed, Title: "Feed"}}, nil
}

func (f *fakeReader) ListTriggered(_ context.Context, stream string, _ int) ([]reader.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := f.triggered
	if labelled, ok := f.labelled[stream]; ok {
		ids = labelled
	}
	out := make([]reader.Item, 0, len(ids))
	for _, id := range ids {
		out = append(out, f.items[id])
	}
	return out, nil
}

func (f *fakeReader) GetItem(_ context.Context, id string) (*reader.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	item, ok := f.items[id]
	if !ok {
		return nil, reader.ErrItemNotFound
	}
	return &item, nil
}

type fakeTasks struct {
	mu    sync.Mutex
	calls []schemas.TaskCreateSchema
	ids   []string
	err   error
	// existing is returned, as already in the worker, instead of a new task.
	existing *entities.Task
	// beforeCreate runs at the start of CreateWorkerTask.
	beforeCreate func(ctx context.Context) error
	tagCalls     []schemas.TaskSetTagsSchema
	tagErr       error
}

func (f *fakeTasks) CreateWorkerTask(ctx context.Context, id string, schema schemas.TaskCreateSchema) (*entities.Task, error) {
	if f.beforeCreate != nil {
		if err := f.beforeCreate(ctx); err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.calls = append(f.calls, schema)
	f.ids = append(f.ids, id)
	if f.existing != nil {
		task := *f.existing
		task.WasCreated = false
		return &task, nil
	}
	return &entities.Task{WasCreated: true, Tags: schema.Tags}, nil
}

func (f *fakeTasks) SetWorkerTaskTags(_ context.Context, _, taskID string, schema schemas.TaskSetTagsSchema) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tagCalls = append(f.tagCalls, schema)
	if f.tagErr != nil {
		return nil, f.tagErr
	}
	if f.existing != nil && f.existing.Hash == taskID {
		f.existing.Tags = append([]string(nil), schema.Tags...)
	}
	return schema.Tags, nil
}

func (f *fakeTasks) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fixture struct {
	db      *database.Database
	service *Service
	reader  *fakeReader
	tasks   *fakeTasks
	source  *entities.RSSSource
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Setenv("ENCRYPTION_KEY", testKey)
	crypto, err := cryptoService.NewCryptoService()
	if err != nil {
		t.Fatalf("crypto: %v", err)
	}
	db := database.SetupTestDBWithForeignKeys(t)
	fake := &fakeReader{items: map[string]reader.Item{
		testItemOne:  {ID: testItemOne, FeedID: testFeed, Title: "One", Content: `<a href="` + testMagnet + `">m</a>`},
		"no-magnet":  {ID: "no-magnet", FeedID: testFeed, Title: "Two", Content: "nothing here"},
		"other-feed": {ID: "other-feed", FeedID: "feed/2", Title: "Three", Content: testMagnet},
	}}
	tasks := &fakeTasks{}
	factory := func(kind string, cfg reader.Config) (reader.Reader, error) {
		if kind != entities.RSSSourceKindGReader {
			return nil, errors.New("unknown kind")
		}
		fake.mu.Lock()
		fake.lastCfg = cfg
		fake.mu.Unlock()
		return fake, nil
	}
	service := NewService(db, crypto, tasks, factory)
	source, err := service.Create(context.Background(), Input{Name: "Reader", Kind: entities.RSSSourceKindGReader, BaseURL: "https://reader.example/api/greader.php", Username: "alice", Secret: "api-pass", PollIntervalSeconds: 60, Enabled: true})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	return &fixture{db: db, service: service, reader: fake, tasks: tasks, source: source}
}

func (f *fixture) addRule(t *testing.T, feedID string) *entities.RSSSourceRule {
	t.Helper()
	rule, err := f.service.CreateRule(context.Background(), f.source.UUID, RuleInput{FeedID: feedID, WorkerUUID: uuid.New(), Category: "Games", Tags: []string{"rss", " rss ", ""}, Enabled: true})
	if err != nil {
		t.Fatalf("create rule: %v", err)
	}
	return rule
}

func TestCreateStoresSecretEncryptedAndDefaultsTrigger(t *testing.T) {
	f := newFixture(t)
	if f.source.EncryptedSecret == "" || f.source.EncryptedSecret == "api-pass" {
		t.Fatalf("secret was not encrypted: %q", f.source.EncryptedSecret)
	}
	if f.source.Trigger != "user/-/label/gardarr" {
		t.Fatalf("unexpected default trigger %q", f.source.Trigger)
	}
	if err := f.service.Test(context.Background(), f.source.UUID); err != nil {
		t.Fatalf("Test: %v", err)
	}
	if f.reader.lastCfg.Secret != "api-pass" {
		t.Fatalf("reader got secret %q", f.reader.lastCfg.Secret)
	}
}

func TestCreateValidation(t *testing.T) {
	f := newFixture(t)
	cases := []Input{
		{Name: "", Kind: entities.RSSSourceKindGReader, BaseURL: "https://x"},
		{Name: "x", Kind: entities.RSSSourceKindGReader, BaseURL: "https://x", PollIntervalSeconds: 10},
		{Name: "x", Kind: "unknown", BaseURL: "https://x"},
	}
	for _, input := range cases {
		if _, err := f.service.Create(context.Background(), input); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected invalid input for %+v, got %v", input, err)
		}
	}
}

func TestGrabSendsMagnetWithRule(t *testing.T) {
	f := newFixture(t)
	rule := f.addRule(t, testFeed)

	result, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, "")
	if err != nil {
		t.Fatalf("Grab: %v", err)
	}
	if result.Status != entities.RSSGrabStatusSent {
		t.Fatalf("expected sent, got %s (%s)", result.Status, result.Grab.Error)
	}
	if f.tasks.count() != 1 || f.tasks.calls[0].MagnetURI != testMagnet || f.tasks.calls[0].Category != "Games" {
		t.Fatalf("unexpected task calls %+v", f.tasks.calls)
	}
	if len(f.tasks.calls[0].Tags) != 1 || f.tasks.ids[0] != rule.WorkerUUID.String() {
		t.Fatalf("unexpected tags or worker: %+v %v", f.tasks.calls[0].Tags, f.tasks.ids)
	}

	again, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, "")
	if err != nil {
		t.Fatalf("second Grab: %v", err)
	}
	if again.Status != entities.RSSGrabStatusDuplicate || again.Grab.Status != entities.RSSGrabStatusSent {
		t.Fatalf("expected duplicate of sent grab, got %+v", again)
	}
	if f.tasks.count() != 1 {
		t.Fatalf("duplicate grab created another task")
	}
}

func TestGrabWithoutRuleCanBeRetriedByPush(t *testing.T) {
	f := newFixture(t)
	result, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, "")
	if err != nil {
		t.Fatalf("Grab: %v", err)
	}
	if result.Status != entities.RSSGrabStatusNoRule || f.tasks.count() != 0 {
		t.Fatalf("expected no_rule without task, got %s", result.Status)
	}
	f.addRule(t, testFeed)
	retried, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, "")
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if retried.Status != entities.RSSGrabStatusSent || f.tasks.count() != 1 {
		t.Fatalf("expected retry to send, got %s", retried.Status)
	}
}

func TestGrabNoMagnetAndTaskFailure(t *testing.T) {
	f := newFixture(t)
	f.addRule(t, testFeed)
	result, err := f.service.Grab(context.Background(), f.source.UUID, "no-magnet", "")
	if err != nil || result.Status != entities.RSSGrabStatusNoMagnet {
		t.Fatalf("expected no_magnet, got %+v %v", result, err)
	}

	f.reader.items["fails"] = reader.Item{ID: "fails", FeedID: testFeed, Content: testMagnet}
	f.tasks.err = errors.New("worker offline")
	result, err = f.service.Grab(context.Background(), f.source.UUID, "fails", "")
	if err != nil || result.Status != entities.RSSGrabStatusFailed || result.Grab.Error != "worker offline" {
		t.Fatalf("expected failed, got %+v %v", result, err)
	}
}

func TestGrabErrors(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Grab(context.Background(), f.source.UUID, "missing", ""); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("expected item not found, got %v", err)
	}
	if _, err := f.service.Grab(context.Background(), uuid.New(), testItemOne, ""); !errors.Is(err, repo.ErrNotFound) {
		t.Fatalf("expected source not found, got %v", err)
	}
	disabled := false
	if _, err := f.service.Patch(context.Background(), f.source.UUID, PatchInput{Enabled: &disabled}); err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if _, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, ""); !errors.Is(err, ErrSourceDisabled) {
		t.Fatalf("expected disabled, got %v", err)
	}
}

func TestPollDueGrabsNewItemsOnceAndRespectsInterval(t *testing.T) {
	f := newFixture(t)
	f.addRule(t, testFeed)
	f.reader.triggered = []string{testItemOne, "other-feed"}
	now := time.Now().UTC()

	f.service.PollDue(context.Background(), now)
	if f.tasks.count() != 1 {
		t.Fatalf("expected one task, got %d", f.tasks.count())
	}
	grabs, total, err := f.service.ListGrabs(context.Background(), f.source.UUID, 10, 0)
	if err != nil || total != 2 {
		t.Fatalf("expected two grab records, got %d %v", total, err)
	}
	statuses := map[string]string{}
	for _, grab := range grabs {
		statuses[grab.ItemID] = grab.Status
		if grab.Trigger != entities.RSSGrabTriggerPoll {
			t.Fatalf("unexpected trigger %s", grab.Trigger)
		}
	}
	if statuses[testItemOne] != entities.RSSGrabStatusSent || statuses["other-feed"] != entities.RSSGrabStatusNoRule {
		t.Fatalf("unexpected statuses %v", statuses)
	}

	// Not due yet: nothing happens even with a new item.
	f.reader.items["new"] = reader.Item{ID: "new", FeedID: testFeed, Content: "magnet:?xt=urn:btih:" + strings.Repeat("b", 40)}
	f.reader.triggered = append(f.reader.triggered, "new")
	f.service.PollDue(context.Background(), now.Add(30*time.Second))
	if f.tasks.count() != 1 {
		t.Fatalf("poll ran before its interval")
	}

	// Due: only the new item is grabbed; the no_rule item is not retried by polling.
	f.addRule(t, "feed/2")
	f.service.PollDue(context.Background(), now.Add(61*time.Second))
	if f.tasks.count() != 2 {
		t.Fatalf("expected exactly one more task, got %d", f.tasks.count())
	}
	source, err := f.service.Get(context.Background(), f.source.UUID)
	if err != nil || source.LastPolledAt == nil || source.LastError != "" {
		t.Fatalf("poll result not stored: %+v %v", source, err)
	}
}

func TestPushOnlySourceIsNeverPolled(t *testing.T) {
	f := newFixture(t)
	f.addRule(t, testFeed)
	zero := 0
	if _, err := f.service.Patch(context.Background(), f.source.UUID, PatchInput{PollIntervalSeconds: &zero}); err != nil {
		t.Fatalf("Patch: %v", err)
	}
	f.reader.triggered = []string{testItemOne}
	f.service.PollDue(context.Background(), time.Now())
	if f.tasks.count() != 0 {
		t.Fatalf("push-only source was polled")
	}
}

func TestRuleCRUD(t *testing.T) {
	f := newFixture(t)
	rule := f.addRule(t, testFeed)
	if _, err := f.service.CreateRule(context.Background(), f.source.UUID, RuleInput{FeedID: testFeed, WorkerUUID: uuid.New()}); !errors.Is(err, repo.ErrRuleExists) {
		t.Fatalf("expected duplicate rule error, got %v", err)
	}
	category := "Other"
	tags := []string{"a", "b"}
	patched, err := f.service.PatchRule(context.Background(), f.source.UUID, rule.UUID, RulePatchInput{Category: &category, Tags: &tags})
	if err != nil {
		t.Fatalf("PatchRule: %v", err)
	}
	if patched.Category != "Other" || len(patched.Tags) != 2 || patched.WorkerUUID != rule.WorkerUUID {
		t.Fatalf("unexpected patched rule %+v", patched)
	}
	if err := f.service.DeleteRule(context.Background(), f.source.UUID, rule.UUID); err != nil {
		t.Fatalf("DeleteRule: %v", err)
	}
	if err := f.service.DeleteRule(context.Background(), f.source.UUID, rule.UUID); !errors.Is(err, repo.ErrRuleNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestDeleteSourceWithRulesAndGrabsUnderForeignKeys(t *testing.T) {
	f := newFixture(t)
	f.addRule(t, testFeed)
	if _, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, ""); err != nil {
		t.Fatalf("Grab: %v", err)
	}
	if err := f.service.Delete(context.Background(), f.source.UUID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	for _, model := range []interface{}{&models.RSSSource{}, &models.RSSSourceRule{}, &models.RSSSourceGrab{}} {
		var count int64
		if err := f.db.DB.Model(model).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("expected %T rows to be deleted, got %d %v", model, count, err)
		}
	}
}

const multiQuality = `<ul>` +
	`<li>720p WEB <a href="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa">Magnet</a></li>` +
	`<li>1080p WEB-DL x265 <a href="magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb">Magnet</a></li>` +
	`<li>2160p HDR CAM <a href="magnet:?xt=urn:btih:cccccccccccccccccccccccccccccccccccccccc">Magnet</a></li>` +
	`</ul>`

func (f *fixture) addQualityRule(t *testing.T, profiles, excludes []string, mode string) {
	t.Helper()
	if _, err := f.service.CreateRule(context.Background(), f.source.UUID, RuleInput{
		FeedID: testFeed, WorkerUUID: uuid.New(), QualityProfiles: profiles, ExcludeTerms: excludes, ChoiceMode: mode, Enabled: true,
	}); err != nil {
		t.Fatalf("create rule: %v", err)
	}
}

func (f *fixture) lastMagnet(t *testing.T) string {
	t.Helper()
	f.tasks.mu.Lock()
	defer f.tasks.mu.Unlock()
	if len(f.tasks.calls) == 0 {
		t.Fatalf("no task created")
	}
	return f.tasks.calls[len(f.tasks.calls)-1].MagnetURI
}

func TestGrabPicksQualityByProfilesAndExclusions(t *testing.T) {
	f := newFixture(t)
	f.reader.items["movie"] = reader.Item{ID: "movie", FeedID: testFeed, Title: "Movie", Content: multiQuality}
	f.addQualityRule(t, []string{"2160p", "1080p hevc", "1080p"}, []string{"cam"}, entities.RSSChoiceModeAuto)

	result, err := f.service.Grab(context.Background(), f.source.UUID, "movie", "")
	if err != nil {
		t.Fatalf("Grab: %v", err)
	}
	if result.Status != entities.RSSGrabStatusSent || result.Grab.InfoHash != strings.Repeat("b", 40) || result.Grab.Label != "1080p WEB-DL x265" {
		t.Fatalf("expected the 1080p HEVC magnet, got %+v", result.Grab)
	}
	if len(result.Grab.Candidates) != 3 || result.Grab.Candidates[2].Resolution != "2160p" {
		t.Fatalf("candidates not stored: %+v", result.Grab.Candidates)
	}
	if !strings.Contains(f.lastMagnet(t), strings.Repeat("b", 40)) {
		t.Fatalf("wrong magnet sent: %s", f.lastMagnet(t))
	}
}

func TestGrabNoMatchThenExplicitChoice(t *testing.T) {
	f := newFixture(t)
	f.reader.items["movie"] = reader.Item{ID: "movie", FeedID: testFeed, Title: "Movie", Content: multiQuality}
	f.addQualityRule(t, []string{"480p"}, nil, entities.RSSChoiceModeAuto)

	result, err := f.service.Grab(context.Background(), f.source.UUID, "movie", "")
	if err != nil || result.Status != entities.RSSGrabStatusNoMatch || f.tasks.count() != 0 {
		t.Fatalf("expected no_match without download, got %+v %v", result, err)
	}
	if _, err := f.service.Grab(context.Background(), f.source.UUID, "movie", strings.Repeat("f", 40)); !errors.Is(err, ErrInvalidChoice) {
		t.Fatalf("expected invalid choice, got %v", err)
	}
	// An explicit choice ignores profiles and exclusions.
	chosen, err := f.service.Grab(context.Background(), f.source.UUID, "movie", strings.ToUpper(strings.Repeat("a", 40)))
	if err != nil || chosen.Status != entities.RSSGrabStatusSent || chosen.Grab.Selector != "hash:"+strings.Repeat("a", 40) {
		t.Fatalf("expected explicit choice to be sent, got %+v %v", chosen, err)
	}
	again, err := f.service.Grab(context.Background(), f.source.UUID, "movie", strings.Repeat("a", 40))
	if err != nil || again.Status != entities.RSSGrabStatusDuplicate || f.tasks.count() != 1 {
		t.Fatalf("expected duplicate for the same choice, got %+v %v", again, err)
	}
}

func TestAskModeWaitsForChoice(t *testing.T) {
	f := newFixture(t)
	f.reader.items["movie"] = reader.Item{ID: "movie", FeedID: testFeed, Title: "Movie", Content: multiQuality}
	f.reader.items["single"] = reader.Item{ID: "single", FeedID: testFeed, Title: "Single", Content: testMagnet}
	f.addQualityRule(t, nil, []string{"cam"}, entities.RSSChoiceModeAsk)

	result, err := f.service.Grab(context.Background(), f.source.UUID, "movie", "")
	if err != nil || result.Status != entities.RSSGrabStatusNeedsChoice || len(result.Grab.Candidates) != 3 {
		t.Fatalf("expected needs_choice with candidates, got %+v %v", result, err)
	}
	single, err := f.service.Grab(context.Background(), f.source.UUID, "single", "")
	if err != nil || single.Status != entities.RSSGrabStatusSent {
		t.Fatalf("a single candidate is downloaded directly, got %+v %v", single, err)
	}
	picked, err := f.service.Grab(context.Background(), f.source.UUID, "movie", strings.Repeat("c", 40))
	if err != nil || picked.Status != entities.RSSGrabStatusSent {
		t.Fatalf("expected the pick to be sent, got %+v %v", picked, err)
	}
}

func TestLabelProfilesPickQualityWhileMarking(t *testing.T) {
	f := newFixture(t)
	f.reader.items["movie"] = reader.Item{ID: "movie", FeedID: testFeed, Title: "Movie", Content: multiQuality}
	f.addQualityRule(t, []string{"720p"}, []string{"cam"}, entities.RSSChoiceModeAuto)
	f.reader.variants = []reader.TriggerVariant{
		{Stream: "user/-/label/gardarr:1080p", Profile: "1080p"},
		{Stream: "user/-/label/gardarr:2160p", Profile: "2160p"},
		{Stream: "user/-/label/gardarr: ", Profile: " "},
	}
	f.reader.triggered = []string{"movie"}
	f.reader.labelled = map[string][]string{
		"user/-/label/gardarr:1080p": {"movie"},
		"user/-/label/gardarr:2160p": {"movie"},
	}
	now := time.Now().UTC()
	f.service.PollDue(context.Background(), now)

	grabs, total, err := f.service.ListGrabs(context.Background(), f.source.UUID, 10, 0)
	if err != nil || total != 3 {
		t.Fatalf("expected 3 grabs (rule + two labels), got %d %v", total, err)
	}
	bySelector := map[string]*entities.RSSSourceGrab{}
	for _, grab := range grabs {
		bySelector[grab.Selector] = grab
	}
	if g := bySelector["auto"]; g == nil || g.Status != entities.RSSGrabStatusSent || g.InfoHash != strings.Repeat("a", 40) {
		t.Fatalf("rule should pick 720p: %+v", g)
	}
	if g := bySelector["label:1080p"]; g == nil || g.Status != entities.RSSGrabStatusSent || g.InfoHash != strings.Repeat("b", 40) {
		t.Fatalf("label should pick 1080p: %+v", g)
	}
	// Exclusions of the rule still apply to label profiles: the only 2160p is a CAM.
	if g := bySelector["label:2160p"]; g == nil || g.Status != entities.RSSGrabStatusNoMatch {
		t.Fatalf("label 2160p should be no_match: %+v", g)
	}
	if f.tasks.count() != 2 {
		t.Fatalf("expected 2 downloads, got %d", f.tasks.count())
	}

	// Polling again later does not repeat anything, not even the no_match.
	f.service.PollDue(context.Background(), now.Add(2*time.Minute))
	if _, total, _ := f.service.ListGrabs(context.Background(), f.source.UUID, 10, 0); total != 3 || f.tasks.count() != 2 {
		t.Fatalf("poll repeated work: %d grabs, %d tasks", total, f.tasks.count())
	}
}

func TestSameTorrentFromAnotherItemIsDuplicate(t *testing.T) {
	f := newFixture(t)
	f.addRule(t, testFeed)
	f.reader.items["repost"] = reader.Item{ID: "repost", FeedID: testFeed, Title: "Repost", Content: testMagnet}
	if result, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, ""); err != nil || result.Status != entities.RSSGrabStatusSent {
		t.Fatalf("first grab: %+v %v", result, err)
	}
	result, err := f.service.Grab(context.Background(), f.source.UUID, "repost", "")
	if err != nil || result.Status != entities.RSSGrabStatusDuplicate || !strings.Contains(result.Grab.Error, "One") {
		t.Fatalf("expected duplicate of the first item, got %+v %v", result, err)
	}
	if f.tasks.count() != 1 {
		t.Fatalf("the same torrent was sent twice")
	}
}

func TestRuleQualityValidationAndCandidates(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.CreateRule(context.Background(), f.source.UUID, RuleInput{FeedID: testFeed, WorkerUUID: uuid.New(), ChoiceMode: "sometimes"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected invalid choice mode, got %v", err)
	}
	rule, err := f.service.CreateRule(context.Background(), f.source.UUID, RuleInput{
		FeedID: testFeed, WorkerUUID: uuid.New(), QualityProfiles: []string{" 2160p  HEVC", "4k h.265", "", "1080p"},
	})
	if err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	if len(rule.QualityProfiles) != 2 || rule.QualityProfiles[0] != "2160p HEVC" || rule.ChoiceMode != entities.RSSChoiceModeAuto {
		t.Fatalf("profiles not cleaned: %+v", rule)
	}
	ask := entities.RSSChoiceModeAsk
	excludes := []string{"cam", "ts"}
	patched, err := f.service.PatchRule(context.Background(), f.source.UUID, rule.UUID, RulePatchInput{ChoiceMode: &ask, ExcludeTerms: &excludes})
	if err != nil || patched.ChoiceMode != ask || len(patched.ExcludeTerms) != 2 || len(patched.QualityProfiles) != 2 {
		t.Fatalf("patch: %+v %v", patched, err)
	}

	f.reader.items["movie"] = reader.Item{ID: "movie", FeedID: testFeed, Content: multiQuality}
	candidates, err := f.service.Candidates(context.Background(), f.source.UUID, "movie")
	if err != nil || len(candidates) != 3 || candidates[1].Codec != "x265" {
		t.Fatalf("candidates: %+v %v", candidates, err)
	}
}
