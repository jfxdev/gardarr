package worker

import "github.com/jfxdev/gardarr/internal/entities"

func (r *Repository) GetWorkerDiagnosticSettings(worker *entities.Worker) (*entities.WorkerDiagnosticSettings, error) {
	client, err := r.getClient(worker)
	if err != nil {
		return nil, err
	}
	settings, err := client.GetDiagnosticSettings()
	if err != nil {
		return nil, err
	}
	return &entities.WorkerDiagnosticSettings{
		ListenPort: settings.ListenPort,
		ShareLimits: entities.ShareLimits{
			RatioLimit:               globalLimit(settings.MaxRatioEnabled, settings.MaxRatio),
			SeedingTimeLimit:         globalLimit(settings.MaxSeedingTimeEnabled, settings.MaxSeedingTime),
			InactiveSeedingTimeLimit: globalLimit(settings.MaxInactiveSeedingTimeEnabled, settings.MaxInactiveSeedingTime),
		},
	}, nil
}

func globalLimit[T int | float64](enabled *bool, limit *T) *T {
	if enabled != nil && !*enabled {
		unlimited := T(-1)
		return &unlimited
	}
	if limit != nil && (*limit >= 0 || *limit == -1 && enabled == nil) {
		return limit
	}
	return nil
}
