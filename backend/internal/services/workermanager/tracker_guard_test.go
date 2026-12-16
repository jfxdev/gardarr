package workermanager

import (
	"context"
	"testing"

	apierrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/stretchr/testify/assert"
)

func TestTrackerWritesRefuseSeveralTorrents(t *testing.T) {
	// the guard runs before the worker is looked up, so no dependency is needed
	s := &Service{}
	ctx := context.Background()
	urls := []string{"udp://tracker.example:80"}

	for _, hash := range []string{"all", "*", "abc|def"} {
		t.Run(hash, func(t *testing.T) {
			assert.ErrorIs(t, s.AddWorkerTaskTrackers(ctx, "w", hash, urls), apierrors.ErrInvalidInput)
			assert.ErrorIs(t, s.RemoveWorkerTaskTrackers(ctx, "w", hash, urls), apierrors.ErrInvalidInput)
			assert.ErrorIs(t, s.EditWorkerTaskTracker(ctx, "w", hash, urls[0], "udp://new.example:80"), apierrors.ErrInvalidInput)
		})
	}
}
