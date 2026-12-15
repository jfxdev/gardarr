package workermanager

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/tagrules"
	apierrors "github.com/jfxdev/gardarr/pkg/errors"
	"github.com/jfxdev/gardarr/pkg/logger"
)

// maxLabelNames bounds how many categories or tags one call may remove
const maxLabelNames = 100

// ListWorkerCategories returns the categories registered on one worker's
// qBittorrent server by exact name, sorted, with how many torrents use each.
func (s *Service) ListWorkerCategories(ctx context.Context, workerID string) ([]entities.WorkerCategory, error) {
	worker, err := s.fetchWorker(workerID)
	if err != nil {
		return nil, err
	}

	categories, err := s.repository.ListWorkerCategories(worker)
	if err != nil {
		return nil, fmt.Errorf("failed to list categories: %w", err)
	}
	tasks, err := s.repository.ListWorkerTasks(worker)
	if err != nil {
		return nil, fmt.Errorf("failed to list tasks: %w", err)
	}

	usage := make(map[string]int)
	for _, task := range tasks {
		usage[task.Category]++
	}
	for i := range categories {
		categories[i].Torrents = usage[categories[i].Name]
		categories[i].Untrimmed = isUntrimmed(categories[i].Name)
	}
	sort.Slice(categories, func(i, j int) bool { return categories[i].Name < categories[j].Name })

	return categories, nil
}

// ListWorkerTags returns the tags registered on one worker's qBittorrent
// server by exact name, sorted.
func (s *Service) ListWorkerTags(ctx context.Context, workerID string) ([]entities.WorkerTag, error) {
	worker, err := s.fetchWorker(workerID)
	if err != nil {
		return nil, err
	}

	names, err := s.repository.ListWorkerTags(worker)
	if err != nil {
		return nil, fmt.Errorf("failed to list tags: %w", err)
	}
	sort.Strings(names)

	tags := make([]entities.WorkerTag, len(names))
	for i, name := range names {
		tags[i] = entities.WorkerTag{Name: name, Untrimmed: isUntrimmed(name)}
	}
	return tags, nil
}

// DeleteWorkerTags removes tags by their exact names (surrounding spaces and
// case included) from one worker only, detaching them from its torrents.
// Gardarr's own tags and other workers are left alone. qBittorrent trims tag
// names it receives, so a name with surrounding spaces is refused while its
// trimmed form also exists unrequested: deleting it could remove that tag
// instead. The outcome is verified by listing the tags again.
func (s *Service) DeleteWorkerTags(ctx context.Context, workerID string, names []string) (*entities.WorkerLabelDeletion, error) {
	names, err := exactLabelNames(names, "tag", ",")
	if err != nil {
		return nil, err
	}
	worker, err := s.fetchWorker(workerID)
	if err != nil {
		return nil, err
	}

	before, err := s.repository.ListWorkerTags(worker)
	if err != nil {
		return nil, fmt.Errorf("failed to list tags: %w", err)
	}

	return s.deleteWorkerLabels(workerID, names, before,
		func(name string, existing map[string]struct{}) string {
			trimmed := strings.TrimSpace(name)
			if _, ok := existing[trimmed]; ok && trimmed != name && !slices.Contains(names, trimmed) {
				return fmt.Sprintf("refused: qBittorrent trims tag names, so this could delete tag %q instead; include it in names to delete both", trimmed)
			}
			return ""
		},
		func(toDelete []string) error { return s.repository.DeleteWorkerTags(worker, toDelete) },
		func() ([]string, error) { return s.repository.ListWorkerTags(worker) },
	)
}

// DeleteWorkerCategories removes categories by their exact names (surrounding
// spaces and case included) from one worker only. Their torrents are left
// without a category and no file is touched; Gardarr's own categories and
// other workers are left alone. qBittorrent also removes the subcategories
// of a removed category, so a name with unrequested subcategories is
// refused. The outcome is verified by listing the categories again.
func (s *Service) DeleteWorkerCategories(ctx context.Context, workerID string, names []string) (*entities.WorkerLabelDeletion, error) {
	names, err := exactLabelNames(names, "category", "\r\n")
	if err != nil {
		return nil, err
	}
	worker, err := s.fetchWorker(workerID)
	if err != nil {
		return nil, err
	}

	categories, err := s.repository.ListWorkerCategories(worker)
	if err != nil {
		return nil, fmt.Errorf("failed to list categories: %w", err)
	}

	listNames := func() ([]string, error) {
		listed, err := s.repository.ListWorkerCategories(worker)
		if err != nil {
			return nil, err
		}
		result := make([]string, len(listed))
		for i, category := range listed {
			result[i] = category.Name
		}
		return result, nil
	}
	before := make([]string, len(categories))
	for i, category := range categories {
		before[i] = category.Name
	}

	return s.deleteWorkerLabels(workerID, names, before,
		func(name string, existing map[string]struct{}) string {
			var children []string
			for other := range existing {
				if strings.HasPrefix(other, name+"/") && !slices.Contains(names, other) {
					children = append(children, other)
				}
			}
			if len(children) == 0 {
				return ""
			}
			sort.Strings(children)
			return fmt.Sprintf("refused: qBittorrent would also remove subcategories %q; include them in names to remove them too", children)
		},
		func(toDelete []string) error { return s.repository.RemoveWorkerCategories(worker, toDelete) },
		listNames,
	)
}

// deleteWorkerLabels is the shared flow of DeleteWorkerTags and
// DeleteWorkerCategories: names the worker lacks are reported as not found,
// refuse may veto a name, the rest are removed in one call, and listing
// again tells which are really gone and what else disappeared.
func (s *Service) deleteWorkerLabels(
	workerID string,
	names, before []string,
	refuse func(name string, existing map[string]struct{}) string,
	remove func(names []string) error,
	list func() ([]string, error),
) (*entities.WorkerLabelDeletion, error) {
	result := &entities.WorkerLabelDeletion{
		WorkerID:    workerID,
		Deleted:     []string{},
		NotFound:    []string{},
		AlsoRemoved: []string{},
		Failed:      map[string]string{},
	}

	existing := make(map[string]struct{}, len(before))
	for _, name := range before {
		existing[name] = struct{}{}
	}

	var toDelete []string
	for _, name := range names {
		if _, ok := existing[name]; !ok {
			result.NotFound = append(result.NotFound, name)
			continue
		}
		if reason := refuse(name, existing); reason != "" {
			result.Failed[name] = reason
			continue
		}
		toDelete = append(toDelete, name)
	}
	if len(toDelete) == 0 {
		return result, nil
	}

	if err := remove(toDelete); err != nil {
		return nil, err
	}

	after, err := list()
	if err != nil {
		for _, name := range toDelete {
			result.Failed[name] = "removal sent but could not be verified: " + err.Error()
		}
		return result, nil
	}

	remaining := make(map[string]struct{}, len(after))
	for _, name := range after {
		remaining[name] = struct{}{}
	}
	for _, name := range toDelete {
		if _, ok := remaining[name]; ok {
			result.Failed[name] = "still present after removal: qBittorrent did not remove this exact name"
			continue
		}
		result.Deleted = append(result.Deleted, name)
	}
	for _, name := range before {
		_, kept := remaining[name]
		if !kept && !slices.Contains(toDelete, name) {
			result.AlsoRemoved = append(result.AlsoRemoved, name)
		}
	}
	sort.Strings(result.AlsoRemoved)

	if len(result.AlsoRemoved) > 0 {
		logger.Info("worker labels removed beyond the requested names", "worker_id", workerID, "names", result.AlsoRemoved)
	}

	return result, nil
}

// exactLabelNames validates names to remove without trimming them: each must
// contain more than whitespace and none of forbidden. Exact duplicates are
// dropped.
func exactLabelNames(names []string, kind, forbidden string) ([]string, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("%w: at least one %s name is required", apierrors.ErrInvalidInput, kind)
	}
	if len(names) > maxLabelNames {
		return nil, fmt.Errorf("%w: at most %d %s names per call", apierrors.ErrInvalidInput, maxLabelNames, kind)
	}

	result := make([]string, 0, len(names))
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("%w: %s names must not be blank", apierrors.ErrInvalidInput, kind)
		}
		if strings.ContainsAny(name, forbidden) {
			return nil, fmt.Errorf("%w: %s name %q contains a character qBittorrent uses as a separator", apierrors.ErrInvalidInput, kind, name)
		}
		if !slices.Contains(result, name) {
			result = append(result, name)
		}
	}
	return result, nil
}

func isUntrimmed(name string) bool {
	return strings.TrimSpace(name) != name
}

// ApplyCategoryDefaultTags adds tags to every existing torrent whose
// qBittorrent category matches category (ignoring case and surrounding
// spaces, like Gardarr matches categories elsewhere), on workerID or, when
// it is empty, on every worker. It only adds: manual tags stay, a torrent
// that already has a tag is left alone, and a scoped tag is skipped on a
// torrent that already holds another value of its scope rather than
// replacing that value. Running it again changes nothing. Each update is
// verified by listing the worker's torrents again.
func (s *Service) ApplyCategoryDefaultTags(ctx context.Context, category string, tags []string, workerID string) (*entities.DefaultTagsResult, error) {
	category = strings.TrimSpace(category)
	if category == "" {
		return nil, fmt.Errorf("%w: category is required", apierrors.ErrInvalidInput)
	}
	tags, err := defaultTagsToApply(tags)
	if err != nil {
		return nil, err
	}

	var workers []*entities.Worker
	if workerID != "" {
		worker, err := s.fetchWorker(workerID)
		if err != nil {
			return nil, err
		}
		workers = []*entities.Worker{worker}
	} else if workers, err = s.ListWorkersBasic(); err != nil {
		return nil, fmt.Errorf("failed to list workers: %w", err)
	}

	resultChan := make(chan entities.WorkerDefaultTags, len(workers))
	for _, worker := range workers {
		if h, ok := s.health.Get(worker.UUID); ok && h.Status == entities.WorkerStatusErrored {
			resultChan <- newWorkerDefaultTags(worker, cachedHealthError(h).Error())
			continue
		}
		go func(w *entities.Worker) {
			resultChan <- s.applyDefaultTagsOnWorker(w, category, tags)
		}(worker)
	}

	result := &entities.DefaultTagsResult{Category: category, Tags: tags, Workers: make([]entities.WorkerDefaultTags, 0, len(workers))}
	for range workers {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case outcome := <-resultChan:
			result.Workers = append(result.Workers, outcome)
		}
	}
	sort.Slice(result.Workers, func(i, j int) bool { return result.Workers[i].WorkerID < result.Workers[j].WorkerID })

	return result, nil
}

func newWorkerDefaultTags(worker *entities.Worker, errMsg string) entities.WorkerDefaultTags {
	return entities.WorkerDefaultTags{
		WorkerID: worker.UUID.String(),
		Updated:  []entities.TaggedTorrent{},
		Skipped:  []entities.SkippedTorrentTag{},
		Failed:   []entities.FailedTorrent{},
		Error:    errMsg,
	}
}

func (s *Service) applyDefaultTagsOnWorker(worker *entities.Worker, category string, tags []string) entities.WorkerDefaultTags {
	outcome := newWorkerDefaultTags(worker, "")

	tasks, err := s.repository.ListWorkerTasks(worker)
	if err != nil {
		outcome.Error = fmt.Sprintf("failed to list tasks: %s", err.Error())
		return outcome
	}

	// torrents needing the same tags share one request
	planned := make(map[string][]*entities.Task)
	missingByHash := make(map[string][]string)
	for _, task := range tasks {
		if !strings.EqualFold(strings.TrimSpace(task.Category), category) {
			continue
		}
		outcome.Matched++

		missing, skipped := planDefaultTags(task, tags)
		outcome.Skipped = append(outcome.Skipped, skipped...)
		if len(missing) == 0 {
			outcome.Unchanged++
			continue
		}
		key := strings.Join(missing, ",")
		planned[key] = append(planned[key], task)
		missingByHash[task.Hash] = missing
	}
	if len(planned) == 0 {
		return outcome
	}

	sent := make([]*entities.Task, 0, len(missingByHash))
	for key, group := range planned {
		hashes := make([]string, len(group))
		for i, task := range group {
			hashes[i] = task.Hash
		}
		if err := s.repository.AddWorkerTaskTags(worker, strings.Join(hashes, "|"), strings.Split(key, ",")); err != nil {
			for _, task := range group {
				outcome.Failed = append(outcome.Failed, entities.FailedTorrent{Hash: task.Hash, Name: task.Name, Error: err.Error()})
			}
			continue
		}
		sent = append(sent, group...)
	}

	if len(sent) > 0 {
		s.verifyDefaultTags(worker, sent, missingByHash, &outcome)
	}

	sort.Slice(outcome.Updated, func(i, j int) bool { return outcome.Updated[i].Hash < outcome.Updated[j].Hash })
	sort.Slice(outcome.Failed, func(i, j int) bool { return outcome.Failed[i].Hash < outcome.Failed[j].Hash })
	if len(outcome.Failed) > 0 {
		logger.Error("default tags not applied to every torrent", "worker_id", outcome.WorkerID, "failed", len(outcome.Failed))
	}
	return outcome
}

// verifyDefaultTags reads the worker's torrents back and sorts each sent
// torrent into Updated or Failed by whether it now holds its missing tags.
func (s *Service) verifyDefaultTags(worker *entities.Worker, sent []*entities.Task, missingByHash map[string][]string, outcome *entities.WorkerDefaultTags) {
	after, err := s.repository.ListWorkerTasks(worker)
	if err != nil {
		for _, task := range sent {
			outcome.Failed = append(outcome.Failed, entities.FailedTorrent{Hash: task.Hash, Name: task.Name, Error: "tags sent but could not be verified: " + err.Error()})
		}
		return
	}

	current := make(map[string][]string, len(after))
	for _, task := range after {
		current[task.Hash] = task.Tags
	}
	for _, task := range sent {
		want := missingByHash[task.Hash]
		have, found := current[task.Hash]
		var absent []string
		for _, tag := range want {
			if !slices.Contains(have, tag) {
				absent = append(absent, tag)
			}
		}
		switch {
		case !found:
			outcome.Failed = append(outcome.Failed, entities.FailedTorrent{Hash: task.Hash, Name: task.Name, Error: "torrent no longer listed on the worker"})
		case len(absent) > 0:
			outcome.Failed = append(outcome.Failed, entities.FailedTorrent{Hash: task.Hash, Name: task.Name, Error: fmt.Sprintf("tags missing after update: %q", absent)})
		default:
			outcome.Updated = append(outcome.Updated, entities.TaggedTorrent{Hash: task.Hash, Name: task.Name, Added: want})
		}
	}
}

// planDefaultTags returns the tags of tags that task lacks and can take
// without losing a tag it already has, and the scoped tags it must skip
// because the torrent holds another value of the same scope.
func planDefaultTags(task *entities.Task, tags []string) ([]string, []entities.SkippedTorrentTag) {
	var missing []string
	var skipped []entities.SkippedTorrentTag
	for _, tag := range tags {
		if slices.Contains(task.Tags, tag) {
			continue
		}
		if scope, ok := tagrules.ScopeOf(tag); ok {
			if held := heldScopeValue(task.Tags, scope); held != "" {
				skipped = append(skipped, entities.SkippedTorrentTag{
					Hash:   task.Hash,
					Name:   task.Name,
					Tag:    tag,
					Reason: fmt.Sprintf("torrent already has %q in scope %q", held, scope),
				})
				continue
			}
		}
		missing = append(missing, tag)
	}
	return missing, skipped
}

func heldScopeValue(tags []string, scope string) string {
	for _, tag := range tags {
		if held, ok := tagrules.ScopeOf(tag); ok && held == scope {
			return tag
		}
	}
	return ""
}

// defaultTagsToApply trims and deduplicates a category's default tags and
// rejects any qBittorrent would split or that could not coexist on one
// torrent.
func defaultTagsToApply(tags []string) ([]string, error) {
	result := make([]string, 0, len(tags))
	scopes := make(map[string]string)
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" || slices.Contains(result, tag) {
			continue
		}
		if strings.Contains(tag, ",") {
			return nil, fmt.Errorf("%w: tag %q must not contain a comma", apierrors.ErrInvalidInput, tag)
		}
		if scope, ok := tagrules.ScopeOf(tag); ok {
			if other, exists := scopes[scope]; exists {
				return nil, fmt.Errorf("%w: default tags %q and %q share the exclusive scope %q", apierrors.ErrInvalidInput, other, tag, scope)
			}
			scopes[scope] = tag
		}
		result = append(result, tag)
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("%w: the category has no default tags", apierrors.ErrInvalidInput)
	}
	return result, nil
}
