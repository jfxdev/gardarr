package rsssource

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
	repo "github.com/jfxdev/gardarr/internal/repository/rsssource"
	"github.com/jfxdev/gardarr/internal/services/rsssource/reader"
)

func TestExistingTorrentGetsMissingRuleTags(t *testing.T) {
	f := newFixture(t)
	f.addRule(t, testFeed)
	f.tasks.existing = &entities.Task{Hash: "0123456789abcdef0123456789abcdef01234567", Tags: []string{"manual"}}

	result, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, "")
	if err != nil || result.Status != entities.RSSGrabStatusSent {
		t.Fatalf("expected sent, got %+v %v", result, err)
	}
	if len(f.tasks.tagCalls) != 1 || strings.Join(f.tasks.tagCalls[0].Tags, ",") != "manual,rss" {
		t.Fatalf("expected the rule tag to be added to the existing ones, got %+v", f.tasks.tagCalls)
	}

	// Already tagged: nothing to repair.
	f.reader.items["again"] = reader.Item{ID: "again", FeedID: testFeed, Content: "magnet:?xt=urn:btih:" + strings.Repeat("c", 40)}
	if _, err := f.service.Grab(context.Background(), f.source.UUID, "again", ""); err != nil {
		t.Fatalf("Grab: %v", err)
	}
	if len(f.tasks.tagCalls) != 1 {
		t.Fatalf("a torrent that has the tags must not be retagged, got %d calls", len(f.tasks.tagCalls))
	}
}

func TestTagRepairFailureKeepsGrabRetryable(t *testing.T) {
	f := newFixture(t)
	f.addRule(t, testFeed)
	f.tasks.existing = &entities.Task{Hash: "0123456789abcdef0123456789abcdef01234567"}
	f.tasks.tagErr = errors.New("qBittorrent offline")

	result, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, "")
	if err != nil || result.Status != entities.RSSGrabStatusFailed || !strings.Contains(result.Grab.Error, "qBittorrent offline") {
		t.Fatalf("expected failed, got %+v %v", result, err)
	}

	f.tasks.tagErr = nil
	retried, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, "")
	if err != nil || retried.Status != entities.RSSGrabStatusSent {
		t.Fatalf("expected the retry to tag and send, got %+v %v", retried, err)
	}
	if got := f.tasks.existing.Tags; len(got) != 1 || got[0] != "rss" {
		t.Fatalf("unexpected tags %v", got)
	}
}

func TestCancelledRequestStillStoresOutcome(t *testing.T) {
	f := newFixture(t)
	f.addRule(t, testFeed)
	ctx, cancel := context.WithCancel(context.Background())
	f.tasks.beforeCreate = func(ctx context.Context) error {
		cancel()
		return ctx.Err()
	}

	result, err := f.service.Grab(ctx, f.source.UUID, testItemOne, "")
	if err != nil || result.Status != entities.RSSGrabStatusFailed {
		t.Fatalf("expected the failure to be stored, got %+v %v", result, err)
	}

	f.tasks.beforeCreate = nil
	retried, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, "")
	if err != nil || retried.Status != entities.RSSGrabStatusSent {
		t.Fatalf("expected the retry to send, got %+v %v", retried, err)
	}
}

func insertProcessing(t *testing.T, f *fixture, itemID string, age time.Duration) {
	t.Helper()
	row := models.RSSSourceGrab{
		UUID: uuid.New(), SourceUUID: f.source.UUID, ItemID: itemID, Selector: entities.RSSGrabSelectorAuto,
		Status: "processing", Trigger: entities.RSSGrabTriggerPush, CreatedAt: time.Now().UTC().Add(-age),
	}
	if err := f.db.DB.Create(&row).Error; err != nil {
		t.Fatalf("insert claim: %v", err)
	}
}

func TestAbandonedClaimIsClaimedAgain(t *testing.T) {
	f := newFixture(t)
	f.addRule(t, testFeed)
	f.reader.items["live"] = withID(f.reader.items[testItemOne], "live")
	insertProcessing(t, f, testItemOne, repo.StaleClaimAfter+time.Minute)
	insertProcessing(t, f, "live", time.Minute)

	result, err := f.service.Grab(context.Background(), f.source.UUID, testItemOne, "")
	if err != nil || result.Status != entities.RSSGrabStatusSent {
		t.Fatalf("expected the abandoned claim to be processed, got %+v %v", result, err)
	}
	live, err := f.service.Grab(context.Background(), f.source.UUID, "live", "")
	if err != nil || live.Status != entities.RSSGrabStatusDuplicate || live.Grab.Status != "processing" {
		t.Fatalf("a live claim must not be taken over, got %+v %v", live, err)
	}
}

func TestPollingResumesAbandonedClaim(t *testing.T) {
	f := newFixture(t)
	f.addRule(t, testFeed)
	insertProcessing(t, f, testItemOne, repo.StaleClaimAfter+time.Minute)
	f.reader.triggered = []string{testItemOne}

	f.service.PollDue(context.Background(), time.Now().UTC())
	if f.tasks.count() != 1 {
		t.Fatalf("expected polling to resume the abandoned item, got %d tasks", f.tasks.count())
	}
}

func withID(item reader.Item, id string) reader.Item {
	item.ID = id
	return item
}

func TestTruncateKeepsValidUTF8(t *testing.T) {
	value := "x" + strings.Repeat("é", 600)
	got := truncate(value, maxErrorLength)
	if len(got) > maxErrorLength || !utf8.ValidString(got) {
		t.Fatalf("truncate gave %d bytes, valid=%v", len(got), utf8.ValidString(got))
	}
	if len(got) != maxErrorLength-1 {
		t.Fatalf("expected the cut to move back one byte, got %d", len(got))
	}
	if truncate("short", 10) != "short" {
		t.Fatalf("short values are kept")
	}
}

func TestRetryReclaimsOnlyThatItem(t *testing.T) {
	f := newFixture(t)
	f.reader.items["two"] = withID(f.reader.items["no-magnet"], "two")
	for _, id := range []string{"no-magnet", "two"} {
		if _, err := f.service.Grab(context.Background(), f.source.UUID, id, ""); err != nil {
			t.Fatalf("Grab %s: %v", id, err)
		}
	}
	if _, err := f.service.Grab(context.Background(), f.source.UUID, "no-magnet", ""); err != nil {
		t.Fatalf("retry: %v", err)
	}
	other, err := f.service.repo.GetGrab(context.Background(), f.source.UUID, "two", entities.RSSGrabSelectorAuto)
	if err != nil || other.Status != entities.RSSGrabStatusNoRule {
		t.Fatalf("retrying one item must not touch another, got %+v %v", other, err)
	}
}
