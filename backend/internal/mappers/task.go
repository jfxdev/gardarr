package mappers

import (
	"cmp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
)

func ToTask(e models.TaskResponseModel) *entities.Task {
	status := e.State
	if value, ok := entities.TaskStatuses[e.State]; ok {
		status = value
	}

	workerID, _ := uuid.Parse(e.WorkerID)

	return &entities.Task{
		ID:          e.Hash,
		WorkerID:    workerID,
		Name:        e.Name,
		Hash:        e.Hash,
		CreatedAt:   e.CreatedAt,
		CompletedAt: e.CompletedAt,
		Category:    e.Category,
		Path:        e.Path,
		State:       status,
		Size:        e.Size,
		Priority:    e.Priority,
		MagnetLink: entities.TaskMagnetLink{
			Hash:        e.MagnetLink.Hash,
			DisplayName: e.MagnetLink.DisplayName,
			Trackers:    e.MagnetLink.Trackers,
			ExactLength: e.MagnetLink.ExactLength,
			ExactSource: e.MagnetLink.ExactSource,
		},
		MagnetURI:  e.MagnetURI,
		Popularity: e.Popularity,
		Ratio:      e.Ratio,
		Progress:   e.Progress,
		Pairs: entities.TaskPairs{
			SwarmSeeders:  e.Pairs.SwarmSeeders,
			SwarmLeechers: e.Pairs.SwarmLeechers,
			Seeders:       e.Pairs.Seeders,
			Leechers:      e.Pairs.Leechers,
		},
		NumSeeds:     e.Pairs.Seeders,
		SuperSeeding: e.SuperSeeding,
		Active:       e.Active,
		Tags:         e.Tags,
		Network: entities.TaskNetwork{
			Download: entities.TaskDownload{
				Speed:  e.Network.Download.Speed,
				Amount: e.Network.Download.Amount,
			},
			Upload: entities.TaskUpload{
				Speed:  e.Network.Upload.Speed,
				Amount: e.Network.Upload.Amount,
			},
		},
	}
}

func ToTaskResponse(e *entities.Task) models.TaskResponseModel {
	if e == nil {
		return models.TaskResponseModel{}
	}

	var workerID string
	if e.WorkerID != uuid.Nil {
		workerID = e.WorkerID.String()
	}

	return models.TaskResponseModel{
		ID:          e.ID,
		WorkerID:    workerID,
		Name:        e.Name,
		Hash:        e.Hash,
		CreatedAt:   e.CreatedAt,
		CompletedAt: e.CompletedAt,
		State:       e.State,
		Priority:    e.Priority,
		Active:      e.Active,
		Popularity:  e.Popularity,
		MagnetLink: &models.TaskMagnetLinkResponse{
			Hash:        e.MagnetLink.Hash,
			DisplayName: e.MagnetLink.DisplayName,
			Trackers:    e.MagnetLink.Trackers,
			ExactLength: e.MagnetLink.ExactLength,
			ExactSource: e.MagnetLink.ExactSource,
		},
		MagnetURI:    e.MagnetURI,
		SuperSeeding: e.SuperSeeding,
		Category:     e.Category,
		Path:         e.Path,
		Ratio:        e.Ratio,
		Size:         e.Size,
		Progress:     e.Progress,
		Pairs: models.TaskPairsResponse{
			SwarmSeeders:  e.Pairs.SwarmSeeders,
			SwarmLeechers: e.Pairs.SwarmLeechers,
			Seeders:       e.Pairs.Seeders,
			Leechers:      e.Pairs.Leechers,
		},
		Tags:       e.Tags,
		Metadata:   ToTaskMetadataResponse(e.Metadata),
		WasCreated: e.WasCreated,
		Private:    e.Private,
		Network: models.TaskNetworkResponseModel{
			Download: models.TaskDownloadResponseModel{
				Speed:  e.Network.Download.Speed,
				Amount: e.Network.Download.Amount,
			},
			Upload: models.TaskUploadResponseModel{
				Speed:  e.Network.Upload.Speed,
				Amount: e.Network.Upload.Amount,
			},
		},
	}

}

func ToTasksResponse(tasks []*entities.Task) []models.TaskResponseModel {
	result := make([]models.TaskResponseModel, 0, len(tasks))
	for _, task := range tasks {
		result = append(result, ToTaskResponse(task))
	}
	return result
}

func ToTaskFileResponse(e *entities.TaskFile) models.TaskFileResponse {
	return models.TaskFileResponse{
		Index:        e.Index,
		Name:         e.Name,
		Size:         e.Size,
		Progress:     e.Progress,
		Priority:     e.Priority,
		IsSeed:       e.IsSeed,
		PieceRange:   e.PieceRange,
		Availability: e.Availability,
	}
}

func ToTaskFilesResponse(files []*entities.TaskFile) []models.TaskFileResponse {
	if files == nil {
		return []models.TaskFileResponse{}
	}

	response := make([]models.TaskFileResponse, len(files))
	for i, file := range files {
		response[i] = ToTaskFileResponse(file)
	}
	return response
}

// trackerStatusLabels names the status codes of qBittorrent's torrents/trackers.
var trackerStatusLabels = map[int]string{
	0: "disabled",
	1: "not_contacted",
	2: "working",
	3: "updating",
	4: "not_working",
	5: "tracker_error",
	6: "unreachable",
}

// systemTrackerPrefix starts the pseudo-URLs of the DHT, PeX and LSD entries
// ("** [DHT] **"), which qBittorrent lists along with the trackers.
const systemTrackerPrefix = "** ["

func trackerStatusLabel(status int) string {
	if label, ok := trackerStatusLabels[status]; ok {
		return label
	}
	return "unknown"
}

func ToTaskTrackerResponse(e *entities.TaskTracker) models.TaskTrackerResponse {
	return models.TaskTrackerResponse{
		URL:           e.URL,
		Status:        e.Status,
		StatusLabel:   trackerStatusLabel(e.Status),
		System:        strings.HasPrefix(e.URL, systemTrackerPrefix),
		Tier:          e.Tier,
		NumPeers:      e.NumPeers,
		NumSeeds:      e.NumSeeds,
		NumLeeches:    e.NumLeeches,
		NumDownloaded: e.NumDownloaded,
		Message:       e.Message,
	}
}

// ToTaskTrackersResponse returns the trackers ordered by tier, the order
// qBittorrent tries them in. System entries have a negative tier and come first.
func ToTaskTrackersResponse(trackers []*entities.TaskTracker) []models.TaskTrackerResponse {
	if trackers == nil {
		return []models.TaskTrackerResponse{}
	}

	response := make([]models.TaskTrackerResponse, len(trackers))
	for i, t := range trackers {
		response[i] = ToTaskTrackerResponse(t)
	}
	slices.SortStableFunc(response, func(a, b models.TaskTrackerResponse) int {
		return cmp.Compare(a.Tier, b.Tier)
	})
	return response
}

func ToTaskPeerResponse(e *entities.TaskPeer) models.TaskPeerResponse {
	return models.TaskPeerResponse{
		IP:            e.IP,
		Port:          e.Port,
		Client:        e.Client,
		Flags:         e.Flags,
		FlagsDesc:     e.FlagsDesc,
		Connection:    e.Connection,
		Country:       e.Country,
		CountryCode:   e.CountryCode,
		Downloaded:    e.Downloaded,
		DownloadSpeed: e.DownloadSpeed,
		Progress:      e.Progress,
		Uploaded:      e.Uploaded,
		UploadSpeed:   e.UploadSpeed,
		Relevance:     e.Relevance,
	}
}

func ToTaskPeersResponse(peers []*entities.TaskPeer) []models.TaskPeerResponse {
	if peers == nil {
		return []models.TaskPeerResponse{}
	}

	response := make([]models.TaskPeerResponse, len(peers))
	for i, p := range peers {
		response[i] = ToTaskPeerResponse(p)
	}
	return response
}

func ToTaskStatsResponse(e *entities.TaskStats) models.TaskStatsResponse {
	return models.TaskStatsResponse{
		TotalDiskSize:        e.TotalDiskSize,
		CurrentUploadSpeed:   e.CurrentUploadSpeed,
		CurrentDownloadSpeed: e.CurrentDownloadSpeed,
		AverageRatio:         e.AverageRatio,
		MedianRatio:          e.MedianRatio,
		HighestRatio:         e.HighestRatio,
		LowestRatio:          e.LowestRatio,
		ActiveTasksCount:     e.ActiveTasksCount,
		TotalTasksCount:      e.TotalTasksCount,
		ActiveSeeds:          e.ActiveSeeds,
		ActivePeers:          e.ActivePeers,
		SwarmSeeders:         e.SwarmSeeders,
		SwarmLeechers:        e.SwarmLeechers,
		CategoryUsage:        e.CategoryUsage,
		TagsUsage:            e.TagsUsage,
		WordCloud:            e.WordCloud,
	}
}

func ToTaskStats(m models.TaskStatsResponse) *entities.TaskStats {
	return &entities.TaskStats{
		TotalDiskSize:        m.TotalDiskSize,
		CurrentUploadSpeed:   m.CurrentUploadSpeed,
		CurrentDownloadSpeed: m.CurrentDownloadSpeed,
		AverageRatio:         m.AverageRatio,
		MedianRatio:          m.MedianRatio,
		HighestRatio:         m.HighestRatio,
		LowestRatio:          m.LowestRatio,
		ActiveTasksCount:     m.ActiveTasksCount,
		TotalTasksCount:      m.TotalTasksCount,
		ActiveSeeds:          m.ActiveSeeds,
		ActivePeers:          m.ActivePeers,
		SwarmSeeders:         m.SwarmSeeders,
		SwarmLeechers:        m.SwarmLeechers,
		CategoryUsage:        m.CategoryUsage,
		TagsUsage:            m.TagsUsage,
		WordCloud:            m.WordCloud,
	}
}

func ToTaskLimitsResponse(e *entities.TaskLimits) models.TaskLimitsResponse {
	return models.TaskLimitsResponse{
		DownloadLimit:            e.DownloadLimit,
		UploadLimit:              e.UploadLimit,
		ShareLimit:               e.ShareLimit,
		RatioLimit:               e.RatioLimit,
		SeedingTimeLimit:         e.SeedingTimeLimit,
		InactiveSeedingTimeLimit: e.InactiveSeedingTimeLimit,
	}
}

func ToTaskLimits(m models.TaskLimitsResponse) *entities.TaskLimits {
	return &entities.TaskLimits{
		DownloadLimit:            m.DownloadLimit,
		UploadLimit:              m.UploadLimit,
		ShareLimit:               m.ShareLimit,
		RatioLimit:               m.RatioLimit,
		SeedingTimeLimit:         m.SeedingTimeLimit,
		InactiveSeedingTimeLimit: m.InactiveSeedingTimeLimit,
	}
}
