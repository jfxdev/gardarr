package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/internal/services/workermanager"
	"github.com/jfxdev/gardarr/internal/tagrules"
)

// maxBulkTorrents matches the item limit of schemas.BulkTaskActionSchema
const maxBulkTorrents = 500

// Per-torrent outcomes of a bulk action. A dry run only reports the planned
// ones (would_apply, unchanged); a real run reports what the read-back shows.
const (
	outcomeSucceeded  = "succeeded"
	outcomeSent       = "sent"
	outcomeFailed     = "failed"
	outcomeNotFound   = "not_found"
	outcomeWouldApply = "would_apply"
	outcomeUnchanged  = "unchanged"
)

// torrentFilter selects torrents of one worker with the filters of
// list_torrents, so a bulk action never needs a hand-built hash list.
type torrentFilter struct {
	WorkerID   string   `json:"worker_id" jsonschema:"worker UUID; a filter acts on this worker only"`
	State      string   `json:"state,omitempty" jsonschema:"only torrents in this state (case-insensitive)"`
	States     []string `json:"states,omitempty" jsonschema:"match any of these states (case-insensitive)"`
	Category   string   `json:"category,omitempty" jsonschema:"only torrents in this category"`
	Tag        string   `json:"tag,omitempty" jsonschema:"only torrents carrying this tag"`
	WithoutTag string   `json:"without_tag,omitempty" jsonschema:"only torrents without this exact tag"`
	Untagged   bool     `json:"untagged,omitempty" jsonschema:"true: only torrents with no tags"`
	HasIssue   *bool    `json:"has_issue,omitempty" jsonschema:"true: only torrents tagged by the dead torrent detector; false: only torrents without such a tag"`
	Search     string   `json:"search,omitempty" jsonschema:"case-insensitive substring of the torrent name"`
	// HasMetadata is a pointer so that false filters instead of meaning "unset"
	HasMetadata *bool `json:"has_metadata,omitempty" jsonschema:"true: only torrents with metadata; false: only torrents without"`
}

func (f torrentFilter) listInput() listTorrentsInput {
	return listTorrentsInput{
		WorkerID:    f.WorkerID,
		State:       f.State,
		States:      f.States,
		Category:    f.Category,
		Tag:         f.Tag,
		WithoutTag:  f.WithoutTag,
		Untagged:    f.Untagged,
		HasIssue:    f.HasIssue,
		Search:      f.Search,
		HasMetadata: f.HasMetadata,
	}
}

// selective reports whether the filter narrows the worker's torrents at all.
// An empty filter would act on every torrent, which is refused.
func (f torrentFilter) selective() bool {
	return f.State != "" || len(f.States) > 0 || f.Category != "" || f.Tag != "" || f.WithoutTag != "" ||
		f.Untagged || f.HasIssue != nil || strings.TrimSpace(f.Search) != "" || f.HasMetadata != nil
}

// bulkRequest is a bulk action on explicit torrents (items) or on the
// torrents a filter selects
type bulkRequest struct {
	schema schemas.BulkTaskActionSchema
	items  []torrentRef
	filter *torrentFilter
	dryRun bool
}

// bulkTorrentState is the observed state of a torrent in a bulk result
type bulkTorrentState struct {
	Name     string   `json:"name"`
	State    string   `json:"state"`
	Category string   `json:"category"`
	Tags     []string `json:"tags"`
	Progress float64  `json:"progress"`
}

type bulkOutcome struct {
	WorkerID string `json:"worker_id"`
	Hash     string `json:"hash"`
	Name     string `json:"name,omitempty"`
	Status   string `json:"status"`
	Effect   string `json:"effect,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Torrent is the state read back after the action (the current state in
	// a dry run); it is absent when the torrent is gone or was not read
	Torrent *bulkTorrentState `json:"torrent,omitempty"`
}

type bulkScope struct {
	WorkerID string        `json:"worker_id"`
	Filter   torrentFilter `json:"filter"`
}

type bulkResult struct {
	Action string `json:"action"`
	DryRun bool   `json:"dry_run"`
	// Scope is set when a filter selected the torrents
	Scope   *bulkScope `json:"scope,omitempty"`
	Matched int        `json:"matched"`
	// Succeeded and Failed keep the earlier result: how many torrents each
	// worker accepted, and why a worker's whole batch failed
	Succeeded int               `json:"succeeded"`
	Failed    map[string]string `json:"failed"`
	Counts    map[string]int    `json:"counts"`
	Results   []bulkOutcome     `json:"results"`
}

// bulkTarget is a requested torrent: the torrent as read before the action,
// or the outcome that already settles it (not found, worker unreadable)
type bulkTarget struct {
	workerID string
	before   *entities.Task
	settled  *bulkOutcome
}

// runTorrentBulk validates a bulk request, resolves its torrents, applies the
// action unless it is a dry run, and reads the torrents back to report a
// per-torrent outcome.
func runTorrentBulk(ctx context.Context, workers *workermanager.Service, req bulkRequest) (*bulkResult, error) {
	if err := validateBulkRequest(req); err != nil {
		return nil, err
	}

	result := &bulkResult{Action: req.schema.Action, DryRun: req.dryRun, Failed: map[string]string{}, Counts: map[string]int{}, Results: []bulkOutcome{}}
	var (
		targets []bulkTarget
		err     error
	)
	if req.filter != nil {
		result.Scope = &bulkScope{WorkerID: req.filter.WorkerID, Filter: *req.filter}
		targets, err = filterTargets(ctx, workers, *req.filter)
		if err != nil {
			return nil, err
		}
	} else {
		targets = itemTargets(ctx, workers, req.items, result.Failed)
	}
	schema := req.schema
	for _, target := range targets {
		if target.settled == nil {
			result.Matched++
			schema.Items = append(schema.Items, schemas.BulkTaskItemSchema{WorkerID: target.workerID, Hash: target.before.Hash})
		}
	}

	if req.dryRun {
		for _, target := range targets {
			if target.settled != nil {
				result.add(*target.settled)
			} else {
				result.add(plannedOutcome(schema, target))
			}
		}
		return result, nil
	}

	sent := &entities.BulkTaskActionResult{Failed: map[string]string{}}
	if len(schema.Items) > 0 {
		if sent, err = workers.BulkTaskAction(ctx, schema); err != nil {
			return nil, err
		}
	}
	result.Succeeded += sent.Succeeded
	for workerID, reason := range sent.Failed {
		result.Failed[workerID] = reason
	}

	after := readBack(ctx, workers, targets, sent.Failed)
	for _, target := range targets {
		if target.settled != nil {
			result.add(*target.settled)
			continue
		}
		outcome := bulkOutcome{
			WorkerID: target.workerID,
			Hash:     target.before.Hash,
			Name:     target.before.Name,
			Effect:   describeEffect(schema, target.before),
		}
		if reason, failed := sent.Failed[target.workerID]; failed {
			outcome.Status, outcome.Reason = outcomeFailed, reason
			result.add(outcome)
			continue
		}
		listed := after[target.workerID]
		if listed.err != nil {
			outcome.Status, outcome.Reason = outcomeSent, "the worker accepted the request but could not be read back: "+listed.err.Error()
			result.add(outcome)
			continue
		}
		task := findTask(listed.tasks, target.before.Hash)
		if task != nil {
			outcome.Torrent = observedState(task)
		}
		outcome.Status, outcome.Reason = verifyOutcome(schema, task)
		result.add(outcome)
	}
	return result, nil
}

func (r *bulkResult) add(outcome bulkOutcome) {
	r.Results = append(r.Results, outcome)
	r.Counts[outcome.Status]++
}

func validateBulkRequest(req bulkRequest) error {
	if (len(req.items) > 0) == (req.filter != nil) {
		return errors.New("provide exactly one of items or filter")
	}
	schema := req.schema
	if req.filter != nil {
		if req.filter.WorkerID == "" {
			return errors.New("filter.worker_id is required: a filter acts on one worker")
		}
		if !req.filter.selective() {
			return errors.New("filter needs at least one criterion besides worker_id")
		}
		// Validate the worker ID and the action's fields like an item request.
		schema.Items = []schemas.BulkTaskItemSchema{{WorkerID: req.filter.WorkerID, Hash: "filter"}}
	} else {
		schema.Items = toBulkItems(req.items)
	}
	if err := validate(schema); err != nil {
		return err
	}
	if err := workermanager.ValidateBulkTaskAction(schema); err != nil {
		return err
	}
	if schema.Action == "add_tags" && len(requestedTags(schema.Tags)) == 0 {
		return errors.New("tags are required for add_tags action")
	}
	return nil
}

func filterTargets(ctx context.Context, workers *workermanager.Service, filter torrentFilter) ([]bulkTarget, error) {
	tasks, err := workers.ListWorkerTasks(ctx, filter.WorkerID)
	if err != nil {
		return nil, err
	}
	matched := filterTorrents(tasks, filter.listInput())
	if len(matched) > maxBulkTorrents {
		return nil, fmt.Errorf("filter matches %d torrents, more than the %d one call can act on; narrow the filter", len(matched), maxBulkTorrents)
	}
	order, _ := torrentOrder("", "")
	slices.SortStableFunc(matched, order)
	targets := make([]bulkTarget, len(matched))
	for i, task := range matched {
		targets[i] = bulkTarget{workerID: filter.WorkerID, before: task}
	}
	return targets, nil
}

// itemTargets reads each requested worker once and resolves the requested
// hashes, in request order and without duplicates. Hashes the worker does not
// have, and workers that cannot be read (also recorded in failed), come back
// settled.
func itemTargets(ctx context.Context, workers *workermanager.Service, items []torrentRef, failed map[string]string) []bulkTarget {
	listed := map[string]workerTasks{}
	seen := map[string]bool{}
	var targets []bulkTarget
	for _, item := range items {
		hash := strings.TrimSpace(item.Hash)
		key := item.WorkerID + ":" + strings.ToLower(hash)
		if seen[key] {
			continue
		}
		seen[key] = true

		worker, ok := listed[item.WorkerID]
		if !ok {
			tasks, err := workers.ListWorkerTasks(ctx, item.WorkerID)
			worker = workerTasks{tasks: tasks, err: err}
			listed[item.WorkerID] = worker
			if err != nil {
				failed[item.WorkerID] = err.Error()
			}
		}
		settle := func(status, reason string) {
			targets = append(targets, bulkTarget{workerID: item.WorkerID, settled: &bulkOutcome{
				WorkerID: item.WorkerID, Hash: hash, Status: status, Reason: reason,
			}})
		}
		if worker.err != nil {
			settle(outcomeFailed, "could not read the worker: "+worker.err.Error())
			continue
		}
		task := findTask(worker.tasks, hash)
		if task == nil {
			settle(outcomeNotFound, "the worker has no torrent with this hash")
			continue
		}
		targets = append(targets, bulkTarget{workerID: item.WorkerID, before: task})
	}
	return targets
}

type workerTasks struct {
	tasks []*entities.Task
	err   error
}

// readBack lists each worker that accepted the action once more
func readBack(ctx context.Context, workers *workermanager.Service, targets []bulkTarget, failed map[string]string) map[string]workerTasks {
	after := map[string]workerTasks{}
	for _, target := range targets {
		if _, done := after[target.workerID]; done || target.settled != nil {
			continue
		}
		if _, skip := failed[target.workerID]; skip {
			continue
		}
		tasks, err := workers.ListWorkerTasks(ctx, target.workerID)
		after[target.workerID] = workerTasks{tasks: tasks, err: err}
	}
	return after
}

func findTask(tasks []*entities.Task, hash string) *entities.Task {
	for _, task := range tasks {
		if task != nil && strings.EqualFold(task.Hash, hash) {
			return task
		}
	}
	return nil
}

func observedState(task *entities.Task) *bulkTorrentState {
	tags := task.Tags
	if tags == nil {
		tags = []string{}
	}
	return &bulkTorrentState{Name: task.Name, State: task.State, Category: task.Category, Tags: tags, Progress: task.Progress}
}

func plannedOutcome(schema schemas.BulkTaskActionSchema, target bulkTarget) bulkOutcome {
	outcome := bulkOutcome{
		WorkerID: target.workerID,
		Hash:     target.before.Hash,
		Name:     target.before.Name,
		Status:   outcomeWouldApply,
		Effect:   describeEffect(schema, target.before),
		Torrent:  observedState(target.before),
	}
	if reason := alreadyApplied(schema, target.before); reason != "" {
		outcome.Status, outcome.Reason = outcomeUnchanged, reason
	}
	return outcome
}

// alreadyApplied explains why the action would not change the torrent, or
// returns "" when it would (or when that cannot be told in advance).
func alreadyApplied(schema schemas.BulkTaskActionSchema, task *entities.Task) string {
	switch schema.Action {
	case "stop":
		if isStopped(task.State) {
			return "already stopped"
		}
	case "start":
		if !isStopped(task.State) && !isForced(task.State) {
			return "already started"
		}
	case "force_resume":
		if isForced(task.State) {
			return "already force-started"
		}
	case "set_category":
		if sameCategory(task.Category, *schema.Category) {
			return "already in this category"
		}
	case "add_tags":
		if len(missingFrom(requestedTags(schema.Tags), task.Tags)) == 0 {
			return "already has these tags"
		}
	}
	return ""
}

func describeEffect(schema schemas.BulkTaskActionSchema, task *entities.Task) string {
	switch schema.Action {
	case "set_category":
		category := strings.TrimSpace(*schema.Category)
		if category == "" {
			return fmt.Sprintf("remove category %q", task.Category)
		}
		return fmt.Sprintf("set category %q (was %q)", category, task.Category)
	case "add_tags":
		effect := "add tags: " + strings.Join(missingFrom(requestedTags(schema.Tags), task.Tags), ", ")
		if conflicts := conflictingScopedTags(task.Tags, requestedTags(schema.Tags)); len(conflicts) > 0 {
			effect += "; remove tags of the same scope: " + strings.Join(conflicts, ", ")
		}
		return effect
	case "add_tracker", "remove_tracker":
		return strings.ReplaceAll(schema.Action, "_", " ") + "s: " + strings.Join(schema.Trackers, ", ")
	case "delete":
		if schema.Purge {
			return "remove the torrent and delete its files"
		}
		return "remove the torrent, keep its files"
	default:
		return strings.ReplaceAll(schema.Action, "_", " ")
	}
}

// verifyOutcome compares the torrent read back after the action with what
// the action should have done. Effects the torrent list cannot show are
// reported as sent: qBittorrent accepted them, nothing more is known.
func verifyOutcome(schema schemas.BulkTaskActionSchema, task *entities.Task) (string, string) {
	if schema.Action == "delete" {
		if task == nil {
			return outcomeSucceeded, ""
		}
		return outcomeSent, "the torrent is still listed; qBittorrent may still be removing it"
	}
	if task == nil {
		return outcomeFailed, "the torrent is no longer listed"
	}
	switch schema.Action {
	case "stop":
		if isStopped(task.State) {
			return outcomeSucceeded, ""
		}
		return outcomeSent, "state is " + task.State + "; qBittorrent may still be applying the stop"
	case "start":
		if !isStopped(task.State) {
			return outcomeSucceeded, ""
		}
		return outcomeSent, "state is " + task.State + "; qBittorrent may still be applying the start"
	case "force_resume":
		if isForced(task.State) {
			return outcomeSucceeded, ""
		}
		return outcomeSent, "state is " + task.State + "; qBittorrent may still be applying the forced start"
	case "force_recheck":
		if strings.HasPrefix(task.State, "CHECKING_") {
			return outcomeSucceeded, ""
		}
		return outcomeSent, "state is " + task.State + "; the check may be queued or already finished"
	case "set_category":
		if sameCategory(task.Category, *schema.Category) {
			return outcomeSucceeded, ""
		}
		return outcomeFailed, fmt.Sprintf("category is %q after the change", task.Category)
	case "add_tags":
		if missing := missingFrom(requestedTags(schema.Tags), task.Tags); len(missing) > 0 {
			return outcomeFailed, "missing tags after the change: " + strings.Join(missing, ", ")
		}
		return outcomeSucceeded, ""
	default:
		return outcomeSent, "the torrent list does not show this effect"
	}
}

// sameCategory compares categories the way the worker repository applies
// them: trimmed, and matching an existing category regardless of case
func sameCategory(current, requested string) bool {
	return strings.EqualFold(current, strings.TrimSpace(requested))
}

func isStopped(state string) bool {
	return strings.HasPrefix(state, "STOPPED_") || strings.HasPrefix(state, "PAUSED_")
}

func isForced(state string) bool {
	return strings.HasPrefix(state, "FORCED_")
}

// requestedTags normalizes tags the way the worker repository does before
// adding them: trimmed, without blanks or duplicates, and only the last tag
// of each scope.
func requestedTags(tags []string) []string {
	var unique []string
	for _, tag := range tags {
		if tag = strings.TrimSpace(tag); tag != "" && !slices.Contains(unique, tag) {
			unique = append(unique, tag)
		}
	}
	var result []string
	for i, tag := range unique {
		if !sharesScope(tag, unique[i+1:]) {
			result = append(result, tag)
		}
	}
	return result
}

func missingFrom(want, have []string) []string {
	missing := []string{}
	for _, tag := range want {
		if !slices.Contains(have, tag) {
			missing = append(missing, tag)
		}
	}
	return missing
}

// conflictingScopedTags lists the current tags that adding incoming replaces:
// same scope, different value
func conflictingScopedTags(current, incoming []string) []string {
	var conflicts []string
	for _, tag := range current {
		if !slices.Contains(incoming, tag) && sharesScope(tag, incoming) {
			conflicts = append(conflicts, tag)
		}
	}
	return conflicts
}

// sharesScope reports whether tag is scoped and one of others has its scope
func sharesScope(tag string, others []string) bool {
	scope, ok := tagrules.ScopeOf(tag)
	return ok && slices.ContainsFunc(others, func(other string) bool {
		otherScope, scoped := tagrules.ScopeOf(other)
		return scoped && otherScope == scope
	})
}
