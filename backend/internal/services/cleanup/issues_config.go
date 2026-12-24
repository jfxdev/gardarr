package cleanup

import (
	"context"
	"slices"
	"strings"

	"github.com/jfxdev/gardarr/internal/models"
)

func defaultIssueSettings() IssueSettings {
	return IssueSettings{
		AutoTag:            true,
		StalledDays:        DefaultStalledDays,
		NoSourcesDays:      DefaultNoSourcesDays,
		UnregisteredHours:  DefaultUnregisteredHours,
		StalledAction:      ActionNone,
		UnregisteredAction: ActionNone,
		MissingFilesAction: ActionNone,
		NoSourcesAction:    ActionNone,
	}
}

func issueSettingsRow(settings IssueSettings) models.TorrentIssueSettings {
	return models.TorrentIssueSettings{
		ID:                 models.TorrentIssueSettingsID,
		Enabled:            settings.Enabled,
		AutoTag:            settings.AutoTag,
		StalledDays:        settings.StalledDays,
		NoSourcesDays:      settings.NoSourcesDays,
		UnregisteredHours:  settings.UnregisteredHours,
		StalledAction:      settings.StalledAction,
		UnregisteredAction: settings.UnregisteredAction,
		MissingFilesAction: settings.MissingFilesAction,
		NoSourcesAction:    settings.NoSourcesAction,
	}
}

func issueSettingsFromRow(row models.TorrentIssueSettings) IssueSettings {
	return IssueSettings{
		Enabled:            row.Enabled,
		AutoTag:            row.AutoTag,
		StalledDays:        row.StalledDays,
		NoSourcesDays:      row.NoSourcesDays,
		UnregisteredHours:  row.UnregisteredHours,
		StalledAction:      row.StalledAction,
		UnregisteredAction: row.UnregisteredAction,
		MissingFilesAction: row.MissingFilesAction,
		NoSourcesAction:    row.NoSourcesAction,
	}
}

// GetIssueSettings returns the detector settings, with the defaults when none were saved
func (s *Service) GetIssueSettings(ctx context.Context) (*IssueSettings, error) {
	row, err := s.repo.GetIssueSettings(ctx)
	if err != nil {
		return nil, err
	}
	settings := defaultIssueSettings()
	if row != nil {
		settings = issueSettingsFromRow(*row)
	}
	return &settings, nil
}

// SaveIssueSettings changes the fields of the patch and keeps the others
func (s *Service) SaveIssueSettings(ctx context.Context, patch IssueSettingsPatch) (*IssueSettings, error) {
	// Check everything the patch carries before touching the stored settings
	if err := validateIssuePatch(patch); err != nil {
		return nil, err
	}
	row, err := s.repo.MutateIssueSettings(ctx, issueSettingsRow(defaultIssueSettings()), func(row *models.TorrentIssueSettings) error {
		if patch.Enabled != nil {
			row.Enabled = *patch.Enabled
		}
		if patch.AutoTag != nil {
			row.AutoTag = *patch.AutoTag
		}
		setInt(&row.StalledDays, patch.StalledDays)
		setInt(&row.NoSourcesDays, patch.NoSourcesDays)
		setInt(&row.UnregisteredHours, patch.UnregisteredHours)
		setString(&row.StalledAction, patch.StalledAction)
		setString(&row.UnregisteredAction, patch.UnregisteredAction)
		setString(&row.MissingFilesAction, patch.MissingFilesAction)
		setString(&row.NoSourcesAction, patch.NoSourcesAction)
		return nil
	})
	if err != nil {
		return nil, err
	}
	settings := issueSettingsFromRow(*row)
	return &settings, nil
}

func setInt(target *int, value *int) {
	if value != nil {
		*target = *value
	}
}

func setString(target *string, value *string) {
	if value != nil {
		*target = strings.TrimSpace(*value)
	}
}

func validateIssuePatch(patch IssueSettingsPatch) error {
	if patch.StalledDays != nil && (*patch.StalledDays < 1 || *patch.StalledDays > 365) {
		return invalid("stalled_days must be between 1 and 365")
	}
	if patch.NoSourcesDays != nil && (*patch.NoSourcesDays < 1 || *patch.NoSourcesDays > 365) {
		return invalid("no_sources_days must be between 1 and 365")
	}
	if patch.UnregisteredHours != nil && (*patch.UnregisteredHours < 0 || *patch.UnregisteredHours > 720) {
		return invalid("unregistered_hours must be between 0 and 720")
	}
	actions := []struct {
		name  string
		value *string
	}{
		{"stalled_action", patch.StalledAction},
		{"unregistered_action", patch.UnregisteredAction},
		{"missing_files_action", patch.MissingFilesAction},
		{"no_sources_action", patch.NoSourcesAction},
	}
	for _, action := range actions {
		if action.value != nil && !validIssueAction(strings.TrimSpace(*action.value)) {
			return invalid("%s must be none, recheck, reannounce, pause, remove or remove_with_files", action.name)
		}
	}
	return nil
}

// ListIssues returns the confirmed issues, optionally of one worker and/or one reason
func (s *Service) ListIssues(ctx context.Context, workerID, reason string) (*IssueList, error) {
	reason = strings.TrimSpace(reason)
	if reason != "" && !validReason(reason) {
		return nil, invalid("reason must be one of %s", strings.Join(Reasons, ", "))
	}
	if strings.TrimSpace(workerID) != "" {
		id, err := parseWorkerID(workerID)
		if err != nil {
			return nil, err
		}
		workerID = id.String()
	}
	settings, err := s.GetIssueSettings(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.ListIssues(ctx)
	if err != nil {
		return nil, err
	}
	workers, err := s.workers.ListWorkersBasic()
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(workers))
	for _, worker := range workers {
		names[worker.UUID.String()] = worker.Name
	}

	list := &IssueList{Enabled: settings.Enabled, Issues: []Issue{}, Counts: map[string]int{}}
	for _, row := range rows {
		if row.ConfirmedAt == nil || (reason != "" && row.Reason != reason) || (workerID != "" && row.WorkerUUID.String() != workerID) {
			continue
		}
		list.Issues = append(list.Issues, Issue{
			WorkerID: row.WorkerUUID, WorkerName: names[row.WorkerUUID.String()], Hash: row.Hash, Name: row.Name, Category: row.Category,
			Reason: row.Reason, Tag: IssueTag(row.Reason), Detail: row.Detail, Since: row.Since, ConfirmedAt: *row.ConfirmedAt,
			ActionedAt: row.ActionedAt, Suggested: slices.Clone(suggestions[row.Reason]),
		})
		list.Counts[row.Reason]++
	}
	return list, nil
}
