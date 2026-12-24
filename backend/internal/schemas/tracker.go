package schemas

// TrackerTorrentSchema names a torrent on a worker.
type TrackerTorrentSchema struct {
	WorkerID string `json:"worker_id" binding:"required"`
	Hash     string `json:"hash" binding:"required"`
}

// TrackerReinforceSchema reinforces the torrents in items, or, with
// stalled_hours, the public torrents stalled for that long. Send one of the
// two. The numeric limit is checked by the service because gin's "required"
// rejects zero values.
type TrackerReinforceSchema struct {
	Items        []TrackerTorrentSchema `json:"items" binding:"omitempty,max=500,dive"`
	StalledHours int                    `json:"stalled_hours"`
	WorkerIDs    []string               `json:"worker_ids"`
	DryRun       bool                   `json:"dry_run"`
}

// TrackerResolveSchema removes or replaces a dead tracker host on every
// public torrent that has it.
type TrackerResolveSchema struct {
	Host        string   `json:"host" binding:"required"`
	Action      string   `json:"action" binding:"required,oneof=remove replace"`
	ReplaceWith string   `json:"replace_with" binding:"omitempty,url"`
	WorkerIDs   []string `json:"worker_ids"`
	DryRun      bool     `json:"dry_run"`
}

// TrackerSettingsSchema changes the fields it carries; absent fields stay as
// they are.
type TrackerSettingsSchema struct {
	ListURL          *string `json:"list_url" binding:"omitempty,max=2048"`
	AutoReinforce    *bool   `json:"auto_reinforce"`
	AutoStalledHours *int    `json:"auto_stalled_hours"`
	DeadAfterDays    *int    `json:"dead_after_days"`
}
