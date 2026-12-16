package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/jfxdev/gardarr/internal/mappers"
	"github.com/jfxdev/gardarr/internal/models"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/internal/services/workermanager"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type torrentTrackersInput struct {
	torrentRef
	Urls []string `json:"urls" jsonschema:"tracker announce URLs"`
}

type editTrackerInput struct {
	torrentRef
	OrigURL string `json:"orig_url" jsonschema:"URL of the tracker to change, as list_torrent_trackers reports it"`
	NewURL  string `json:"new_url" jsonschema:"new announce URL"`
}

// trackersResult is the result of a tracker write: a message plus the trackers
// read back afterwards, or why they could not be read. The write itself
// succeeded either way.
type trackersResult struct {
	Message   string                       `json:"message"`
	Trackers  []models.TaskTrackerResponse `json:"trackers"`
	ReadError string                       `json:"read_error,omitempty"`
}

func registerTrackerTools(r *registry) {
	workers := r.deps.Workers

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "add_torrent_trackers",
		Description: "Add trackers to a torrent. A tracker the torrent already has is left as it is. Returns the torrent's trackers read back afterwards.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in torrentTrackersInput) (any, error) {
		if err := validate(schemas.TaskAddTrackersSchema{Urls: in.Urls}); err != nil {
			return nil, err
		}
		// qBittorrent 5.2 skips unknown hashes when adding and reports success,
		// so make sure the torrent exists first.
		if _, err := trackerURLs(ctx, workers, in.torrentRef); err != nil {
			return nil, err
		}
		if err := workers.AddWorkerTaskTrackers(ctx, in.WorkerID, in.Hash, in.Urls); err != nil {
			return nil, err
		}
		return readTrackers(ctx, workers, in.torrentRef, "trackers added"), nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "edit_torrent_tracker",
		Description: "Change the URL of one tracker of a torrent, keeping its tier. Returns the torrent's trackers read back afterwards.",
		Annotations: nonDestructive(),
	}, func(ctx context.Context, in editTrackerInput) (any, error) {
		if err := validate(schemas.TaskEditTrackerSchema{OrigURL: in.OrigURL, NewURL: in.NewURL}); err != nil {
			return nil, err
		}
		current, err := trackerURLs(ctx, workers, in.torrentRef)
		if err != nil {
			return nil, err
		}
		if !current[in.OrigURL] {
			return nil, fmt.Errorf("the torrent has no tracker %q", in.OrigURL)
		}
		if current[in.NewURL] {
			return nil, errors.New("the torrent already has a tracker with new_url")
		}
		if err := workers.EditWorkerTaskTracker(ctx, in.WorkerID, in.Hash, in.OrigURL, in.NewURL); err != nil {
			return nil, err
		}
		return readTrackers(ctx, workers, in.torrentRef, "tracker updated"), nil
	})

	addTool(r, accessWrite, &mcp.Tool{
		Name:        "remove_torrent_trackers",
		Description: "Remove trackers from a torrent; nothing is removed if any URL is not one of its trackers. Removing the last one leaves only DHT, PeX and LSD to find peers, which private torrents do not use. Returns the torrent's trackers read back afterwards.",
		Annotations: destructive(),
	}, func(ctx context.Context, in torrentTrackersInput) (any, error) {
		if err := validate(schemas.TaskAddTrackersSchema{Urls: in.Urls}); err != nil {
			return nil, err
		}
		current, err := trackerURLs(ctx, workers, in.torrentRef)
		if err != nil {
			return nil, err
		}
		for _, url := range in.Urls {
			if !current[url] {
				return nil, fmt.Errorf("the torrent has no tracker %q", url)
			}
		}
		if err := workers.RemoveWorkerTaskTrackers(ctx, in.WorkerID, in.Hash, in.Urls); err != nil {
			return nil, err
		}
		return readTrackers(ctx, workers, in.torrentRef, "trackers removed"), nil
	})
}

// trackerURLs returns the URLs of the torrent's trackers, without the DHT, PeX
// and LSD entries.
func trackerURLs(ctx context.Context, workers *workermanager.Service, ref torrentRef) (map[string]bool, error) {
	trackers, err := workers.ListWorkerTaskTrackers(ctx, ref.WorkerID, ref.Hash)
	if err != nil {
		return nil, err
	}
	urls := make(map[string]bool, len(trackers))
	for _, tracker := range mappers.ToTaskTrackersResponse(trackers) {
		if !tracker.System {
			urls[tracker.URL] = true
		}
	}
	return urls, nil
}

func readTrackers(ctx context.Context, workers *workermanager.Service, ref torrentRef, text string) trackersResult {
	trackers, err := workers.ListWorkerTaskTrackers(ctx, ref.WorkerID, ref.Hash)
	if err != nil {
		return trackersResult{Message: text, ReadError: err.Error()}
	}
	return trackersResult{Message: text, Trackers: mappers.ToTaskTrackersResponse(trackers)}
}
