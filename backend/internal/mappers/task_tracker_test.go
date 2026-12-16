package mappers

import (
	"testing"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/stretchr/testify/assert"
)

func TestToTaskTrackerResponseStatusAndSystem(t *testing.T) {
	cases := []struct {
		name       string
		url        string
		status     int
		wantLabel  string
		wantSystem bool
	}{
		{name: "dht disabled", url: "** [DHT] **", status: 0, wantLabel: "disabled", wantSystem: true},
		{name: "not contacted", url: "udp://a", status: 1, wantLabel: "not_contacted"},
		{name: "working", url: "udp://a", status: 2, wantLabel: "working"},
		{name: "updating", url: "udp://a", status: 3, wantLabel: "updating"},
		{name: "not working", url: "udp://a", status: 4, wantLabel: "not_working"},
		{name: "tracker error", url: "udp://a", status: 5, wantLabel: "tracker_error"},
		{name: "unreachable", url: "udp://a", status: 6, wantLabel: "unreachable"},
		{name: "unknown code", url: "udp://a", status: 99, wantLabel: "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ToTaskTrackerResponse(&entities.TaskTracker{URL: tc.url, Status: tc.status})
			assert.Equal(t, tc.wantLabel, got.StatusLabel)
			assert.Equal(t, tc.wantSystem, got.System)
		})
	}
}

func TestToTaskTrackersResponseOrdersByTier(t *testing.T) {
	got := ToTaskTrackersResponse([]*entities.TaskTracker{
		{URL: "udp://c", Tier: 2},
		{URL: "** [DHT] **", Tier: -1},
		{URL: "udp://a", Tier: 0},
		{URL: "udp://b", Tier: 0},
	})

	urls := make([]string, 0, len(got))
	for _, tracker := range got {
		urls = append(urls, tracker.URL)
	}
	assert.Equal(t, []string{"** [DHT] **", "udp://a", "udp://b", "udp://c"}, urls)
}
