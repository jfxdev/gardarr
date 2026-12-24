package cleanup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/models"
	cleanuprepo "github.com/jfxdev/gardarr/internal/repository/cleanup"
	pkgerrors "github.com/jfxdev/gardarr/pkg/errors"
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Config returns the settings, rules and disk guards
func (s *Service) Config(ctx context.Context) (*Config, error) {
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	rules, err := s.ListRules(ctx)
	if err != nil {
		return nil, err
	}
	guards, err := s.ListDiskGuards(ctx)
	if err != nil {
		return nil, err
	}
	issues, err := s.GetIssueSettings(ctx)
	if err != nil {
		return nil, err
	}
	return &Config{Settings: *settings, Rules: rules, DiskGuards: guards, Issues: *issues}, nil
}

// GetSettings returns the shared options, with the defaults when none were saved
func (s *Service) GetSettings(ctx context.Context) (*Settings, error) {
	row, err := s.repo.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return &Settings{ProtectTags: []string{DefaultProtectTag}}, nil
	}
	tags := []string(row.ProtectTags)
	if tags == nil {
		tags = []string{}
	}
	return &Settings{ProtectTags: tags}, nil
}

// SaveSettings replaces the protection tags
func (s *Service) SaveSettings(ctx context.Context, input SettingsInput) (*Settings, error) {
	tags := normalizeTags(input.ProtectTags)
	if err := s.repo.SaveProtectTags(ctx, tags); err != nil {
		return nil, err
	}
	return &Settings{ProtectTags: tags}, nil
}

func normalizeTags(tags []string) []string {
	result := []string{}
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag != "" && !slices.ContainsFunc(result, func(other string) bool { return strings.EqualFold(other, tag) }) {
			result = append(result, tag)
		}
	}
	return result
}

// ListRules returns the default rule (when set) first, then one rule per category
func (s *Service) ListRules(ctx context.Context) ([]Rule, error) {
	rows, err := s.repo.ListRules(ctx)
	if err != nil {
		return nil, err
	}
	categories, err := s.categoryNames(ctx)
	if err != nil {
		return nil, err
	}
	rules := make([]Rule, 0, len(rows))
	for _, row := range rows {
		if row.CategoryID != "" {
			if _, exists := categories[row.CategoryID]; !exists {
				continue // the category is gone; its rule is removed with it
			}
		}
		rules = append(rules, toRule(row, categories))
	}
	slices.SortStableFunc(rules, func(a, b Rule) int {
		switch {
		case a.Scope == DefaultScope && b.Scope != DefaultScope:
			return -1
		case a.Scope != DefaultScope && b.Scope == DefaultScope:
			return 1
		default:
			return strings.Compare(strings.ToLower(a.CategoryName), strings.ToLower(b.CategoryName))
		}
	})
	return rules, nil
}

// GetRule returns the rule of a scope
func (s *Service) GetRule(ctx context.Context, scope string) (*Rule, error) {
	categoryID, err := scopeCategoryID(scope)
	if err != nil {
		return nil, err
	}
	row, err := s.repo.GetRule(ctx, categoryID)
	if errors.Is(err, cleanuprepo.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	categories, err := s.categoryNames(ctx)
	if err != nil {
		return nil, err
	}
	rule := toRule(*row, categories)
	return &rule, nil
}

// SetRule creates or changes the rule of a scope: DefaultScope, or a category ID.
// Only the fields of the patch change. A new rule needs an action and a goal.
func (s *Service) SetRule(ctx context.Context, scope string, patch RulePatch) (*Rule, error) {
	categoryID, err := scopeCategoryID(scope)
	if err != nil {
		return nil, err
	}
	// Check everything the patch carries before touching the stored rule
	if err := validatePatch(patch); err != nil {
		return nil, err
	}
	categories, err := s.categoryNames(ctx)
	if err != nil {
		return nil, err
	}
	if categoryID != "" {
		if _, exists := categories[categoryID]; !exists {
			return nil, fmt.Errorf("%w: category %s", ErrNotFound, categoryID)
		}
	}

	row, err := s.repo.MutateRule(ctx, categoryID, func(rule *models.CleanupRule) error {
		isNew := rule.CreatedAt.IsZero()
		if isNew {
			rule.Condition = ConditionAny
		}
		applyRulePatch(rule, patch)
		return validateRule(rule)
	})
	if err != nil {
		return nil, err
	}
	rule := toRule(*row, categories)
	return &rule, nil
}

// DeleteRule removes the rule of a scope
func (s *Service) DeleteRule(ctx context.Context, scope string) error {
	categoryID, err := scopeCategoryID(scope)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteRule(ctx, categoryID); err != nil {
		if errors.Is(err, cleanuprepo.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

func scopeCategoryID(scope string) (string, error) {
	scope = strings.TrimSpace(scope)
	switch scope {
	case "":
		return "", invalid("scope is required: %q or a category ID", DefaultScope)
	case DefaultScope:
		return "", nil
	default:
		return scope, nil
	}
}

func validatePatch(patch RulePatch) error {
	if patch.MinRatio != nil && *patch.MinRatio < 0 {
		return invalid("min_ratio must be 0 (no goal) or greater")
	}
	if patch.MinSeedMinutes != nil && *patch.MinSeedMinutes < 0 {
		return invalid("min_seed_minutes must be 0 (no goal) or greater")
	}
	if patch.Condition != nil && *patch.Condition != ConditionAny && *patch.Condition != ConditionAll {
		return invalid("condition must be %q or %q", ConditionAny, ConditionAll)
	}
	if patch.Action != nil && !validAction(*patch.Action) {
		return invalid("action must be %q, %q or %q", ActionPause, ActionRemove, ActionRemoveWithFiles)
	}
	return nil
}

func validAction(action string) bool {
	return action == ActionPause || action == ActionRemove || action == ActionRemoveWithFiles
}

func applyRulePatch(rule *models.CleanupRule, patch RulePatch) {
	if patch.Enabled != nil {
		rule.Enabled = *patch.Enabled
	}
	if patch.MinRatio != nil {
		rule.MinRatio = nil
		if *patch.MinRatio > 0 {
			value := *patch.MinRatio
			rule.MinRatio = &value
		}
	}
	if patch.MinSeedMinutes != nil {
		rule.MinSeedMinutes = nil
		if *patch.MinSeedMinutes > 0 {
			value := *patch.MinSeedMinutes
			rule.MinSeedMinutes = &value
		}
	}
	if patch.Condition != nil {
		rule.Condition = *patch.Condition
	}
	if patch.Action != nil {
		rule.Action = *patch.Action
	}
}

// validateRule checks the rule as it will be stored
func validateRule(rule *models.CleanupRule) error {
	if !validAction(rule.Action) {
		return invalid("action is required: %q, %q or %q", ActionPause, ActionRemove, ActionRemoveWithFiles)
	}
	if rule.MinRatio == nil && rule.MinSeedMinutes == nil {
		return invalid("set at least one goal: min_ratio or min_seed_minutes")
	}
	return nil
}

func toRule(row models.CleanupRule, categories map[string]string) Rule {
	rule := Rule{
		UUID:           row.UUID,
		Scope:          DefaultScope,
		Enabled:        row.Enabled,
		MinRatio:       row.MinRatio,
		MinSeedMinutes: row.MinSeedMinutes,
		Condition:      row.Condition,
		Action:         row.Action,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
	}
	if row.CategoryID != "" {
		rule.Scope = row.CategoryID
		rule.CategoryID = row.CategoryID
		rule.CategoryName = categories[row.CategoryID]
	}
	return rule
}

func (s *Service) categoryNames(ctx context.Context) (map[string]string, error) {
	list, err := s.categories.ListCategories(ctx)
	if err != nil {
		return nil, err
	}
	return categoryNameMap(list), nil
}

func categoryNameMap(list []*entities.Category) map[string]string {
	names := make(map[string]string, len(list))
	for _, category := range list {
		names[category.ID] = category.Name
	}
	return names
}

// ListDiskGuards returns the disk guards of every worker that has one
func (s *Service) ListDiskGuards(ctx context.Context) ([]DiskGuard, error) {
	rows, err := s.repo.ListGuards(ctx)
	if err != nil {
		return nil, err
	}
	guards := make([]DiskGuard, len(rows))
	for i, row := range rows {
		guards[i] = toGuard(row)
	}
	return guards, nil
}

// GetDiskGuard returns the disk guard of a worker
func (s *Service) GetDiskGuard(ctx context.Context, workerID string) (*DiskGuard, error) {
	id, err := parseWorkerID(workerID)
	if err != nil {
		return nil, err
	}
	row, err := s.repo.GetGuard(ctx, id)
	if errors.Is(err, cleanuprepo.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	guard := toGuard(*row)
	return &guard, nil
}

// SetDiskGuard creates or changes the disk guard of a worker. Only the fields
// of the patch change. A new guard needs both thresholds.
func (s *Service) SetDiskGuard(ctx context.Context, workerID string, patch DiskGuardPatch) (*DiskGuard, error) {
	id, err := parseWorkerID(workerID)
	if err != nil {
		return nil, err
	}
	if patch.MinFreeGB != nil && *patch.MinFreeGB < 0 {
		return nil, invalid("min_free_gb must be greater than 0")
	}
	if patch.ResumeFreeGB != nil && *patch.ResumeFreeGB < 0 {
		return nil, invalid("resume_free_gb must be greater than 0")
	}
	if _, err := s.workers.GetWorker(ctx, id.String()); err != nil {
		return nil, err
	}

	row, err := s.repo.MutateGuard(ctx, id, func(guard *models.CleanupDiskGuard) error {
		if patch.Enabled != nil {
			guard.Enabled = *patch.Enabled
		}
		if patch.MinFreeGB != nil {
			guard.MinFreeGB = *patch.MinFreeGB
		}
		if patch.ResumeFreeGB != nil {
			guard.ResumeFreeGB = *patch.ResumeFreeGB
		}
		if guard.MinFreeGB <= 0 {
			return invalid("min_free_gb must be greater than 0")
		}
		if guard.ResumeFreeGB <= guard.MinFreeGB {
			return invalid("resume_free_gb must be greater than min_free_gb, so downloads do not flap around one threshold")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	guard := toGuard(*row)
	return &guard, nil
}

// DeleteDiskGuard removes the disk guard of a worker. When the guard still
// keeps downloads paused, they are resumed first so none stays paused for good.
func (s *Service) DeleteDiskGuard(ctx context.Context, workerID string) error {
	id, err := parseWorkerID(workerID)
	if err != nil {
		return err
	}
	row, err := s.repo.GetGuard(ctx, id)
	if errors.Is(err, cleanuprepo.ErrNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if row.Engaged {
		if err := s.releaseGuard(ctx, row); err != nil {
			return fmt.Errorf("could not resume the downloads the guard paused: %w", err)
		}
	}
	if err := s.repo.DeleteGuard(ctx, id); err != nil && !errors.Is(err, cleanuprepo.ErrNotFound) {
		return err
	}
	return nil
}

func parseWorkerID(workerID string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(workerID))
	if err != nil {
		return uuid.Nil, pkgerrors.ErrInvalidUUID
	}
	return id, nil
}

func toGuard(row models.CleanupDiskGuard) DiskGuard {
	return DiskGuard{
		UUID:         row.UUID,
		WorkerID:     row.WorkerUUID,
		Enabled:      row.Enabled,
		MinFreeGB:    row.MinFreeGB,
		ResumeFreeGB: row.ResumeFreeGB,
		Engaged:      row.Engaged,
		EngagedAt:    row.EngagedAt,
		PausedCount:  len(row.PausedHashes),
		CreatedAt:    row.CreatedAt,
		UpdatedAt:    row.UpdatedAt,
	}
}
