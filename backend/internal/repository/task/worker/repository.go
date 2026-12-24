package task

import (
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jfxdev/gardarr/internal/constants"
	"github.com/jfxdev/gardarr/internal/entities"
	"github.com/jfxdev/gardarr/internal/schemas"
	"github.com/jfxdev/gardarr/internal/tagrules"
	"github.com/jfxdev/go-qbt"

	"github.com/jfxdev/gardarr/pkg/errors"
	"github.com/jfxdev/gardarr/pkg/torrentfile"
)

type Repository struct {
	client *qbt.Client
}

func New(client *qbt.Client) *Repository {
	return &Repository{
		client: client,
	}
}

func (s *Repository) List() ([]*entities.Task, error) {
	items, err := s.client.ListTorrents(qbt.ListOptions{})
	if err != nil {
		return nil, err
	}

	result := make([]*entities.Task, len(items))
	for i, item := range items {
		result[i] = toTask(item)
	}

	return result, nil
}

func (s *Repository) Get(hash string) (*entities.Task, error) {
	items, err := s.client.ListTorrents(qbt.ListOptions{})
	if err != nil {
		return nil, err
	}

	for _, item := range items {
		if item.Hash == hash {
			task := toTask(item)
			if !slices.ContainsFunc(items, func(other *qbt.TorrentResponse) bool {
				return other.Hash != hash && other.Name == item.Name
			}) {
				task.LogName = item.Name
			}
			return task, nil
		}
	}

	return nil, errors.ErrTaskNotFound
}

func (s *Repository) Add(schema schemas.TaskCreateSchema) (*entities.Task, error) {
	uri, err := ParseMagnetLink(schema.MagnetURI)
	if err != nil {
		return nil, errors.Wrap(err, "failed to parse magnet link")
	}
	tags, err := validTags(schema.Tags)
	if err != nil {
		return nil, err
	}

	if err := s.client.AddTorrentLink(qbt.TorrentConfig{
		MagnetURI: schema.MagnetURI,
		Category:  schema.Category,
		Directory: schema.Directory,
	}); err != nil {
		return nil, errors.Wrap(err, "failed to add task")
	}

	return s.tagAdded(schema.Category, tags, func(item *qbt.TorrentResponse) bool {
		return strings.EqualFold(item.Hash, uri.Hash) || strings.EqualFold(item.MagnetLink.Hash, uri.Hash)
	})
}

// AddFile adds a torrent from an uploaded .torrent file, mirroring Add's
// magnet flow: hashes (the file's info-hashes, already parsed by the caller
// for the pre-add dedupe check) are used to locate the created task for tag
// application and the response.
func (s *Repository) AddFile(fileName string, fileData []byte, hashes []string, schema schemas.TaskCreateFromFileSchema) (*entities.Task, error) {
	tags, err := validTags(schema.Tags)
	if err != nil {
		return nil, err
	}

	if err := s.client.AddTorrentFile(qbt.TorrentFileConfig{
		FileName:  fileName,
		FileData:  fileData,
		Category:  schema.Category,
		Directory: schema.Directory,
	}); err != nil {
		return nil, errors.Wrap(err, "failed to add task from file")
	}

	return s.tagAdded(schema.Category, tags, func(item *qbt.TorrentResponse) bool {
		return torrentfile.MatchesInfoHash(hashes, item.InfoHashV1, item.InfoHashV2)
	})
}

// addLookupAttempts and addLookupInterval bound how long Add waits for a new
// torrent to show up: qBittorrent adds torrents asynchronously, so a magnet
// may be missing from the list right after torrents/add returns.
var (
	addLookupAttempts = 10
	addLookupInterval = 300 * time.Millisecond
)

// tagAdded locates a torrent that was just added, applies tags to it and
// returns it as read back from qBittorrent, so the caller sees the tags
// that were actually applied. It fails when a requested tag is missing.
func (s *Repository) tagAdded(category string, tags []string, match func(*qbt.TorrentResponse) bool) (*entities.Task, error) {
	item, err := s.findAdded(category, match)
	if err != nil {
		return nil, err
	}
	if len(tags) == 0 {
		return toTask(item), nil
	}

	if err := s.addTorrentTags(item.Hash, tags); err != nil {
		return nil, errors.Wrap(err, "torrent added but its tags could not be set")
	}

	task, err := s.Get(item.Hash)
	if err != nil {
		return nil, errors.Wrap(err, "torrent added but its tags could not be read back")
	}
	if missing := missingTags(tags, task.Tags); len(missing) > 0 {
		return nil, fmt.Errorf("torrent added but qBittorrent did not apply the tags %v (it has %v)", missing, task.Tags)
	}

	return task, nil
}

func (s *Repository) findAdded(category string, match func(*qbt.TorrentResponse) bool) (*qbt.TorrentResponse, error) {
	for attempt := 1; ; attempt++ {
		list, err := s.client.ListTorrents(qbt.ListOptions{Category: category})
		if err != nil {
			return nil, err
		}
		for _, item := range list {
			if match(item) {
				return item, nil
			}
		}
		if attempt >= addLookupAttempts {
			return nil, fmt.Errorf("failed to retrieve created task")
		}
		time.Sleep(addLookupInterval)
	}
}

func (s *Repository) Stop(hash string) error {
	if err := s.client.StopTorrents(hash); err != nil {
		return errors.Wrap(err, "failed to stop torrent")
	}

	return nil
}

func (s *Repository) Delete(id string, deleteFiles bool) error {
	if err := s.client.DeleteTorrents(id, deleteFiles); err != nil {
		return errors.Wrap(err, "failed to delete torrent")
	}

	return nil
}

func (s *Repository) Start(hash string) error {
	if err := s.client.StartTorrents(hash); err != nil {
		return errors.Wrap(err, "failed to start torrent")
	}

	return nil
}

func (s *Repository) ForceResume(hash string) error {
	if err := s.client.ForceStart(hash); err != nil {
		return errors.Wrap(err, "failed to force resume torrent")
	}

	return nil
}

// setTagsAttempts is how many times SetTags writes the tag diff before
// giving up on a torrent whose tags do not match the request.
const setTagsAttempts = 2

// SetTags replaces the complete tag set of a torrent and returns the tags it
// has afterwards, as read back from qBittorrent. It fails unless they match
// the request, so a write qBittorrent did not apply is never reported as done.
func (s *Repository) SetTags(hash string, tags []string) ([]string, error) {
	desired, err := validTags(tags)
	if err != nil {
		return nil, err
	}

	current, err := s.Get(hash)
	if err != nil {
		return nil, err
	}

	for attempt := 1; ; attempt++ {
		tagsToAdd, tagsToRemove := diffTaskTags(strings.Join(current.Tags, ","), desired)
		if len(tagsToAdd) == 0 && len(tagsToRemove) == 0 {
			return current.Tags, nil
		}
		if attempt > setTagsAttempts {
			return nil, fmt.Errorf("qBittorrent did not apply the tags: missing %v, not removed %v (it has %v)", tagsToAdd, tagsToRemove, current.Tags)
		}

		if len(tagsToRemove) > 0 {
			if err := s.removeTorrentTags(hash, tagsToRemove); err != nil {
				return nil, errors.Wrap(err, "failed to remove torrent tags")
			}
		}
		if len(tagsToAdd) > 0 {
			if err := s.addTorrentTags(hash, tagsToAdd); err != nil {
				return nil, errors.Wrap(err, "failed to add torrent tags")
			}
		}

		if current, err = s.Get(hash); err != nil {
			return nil, errors.Wrap(err, "failed to read back torrent tags")
		}
	}
}

// addTorrentTags and removeTorrentTags send tags as the single
// comma-separated field qBittorrent expects. go-qbt sends one "tags" field
// per element, and qBittorrent keeps only the last value of a repeated
// field, so passing the list as is applied (or removed) only the last tag.
func (s *Repository) addTorrentTags(hash string, tags []string) error {
	return s.client.AddTorrentTags(hash, []string{strings.Join(tags, ",")})
}

func (s *Repository) removeTorrentTags(hash string, tags []string) error {
	return s.client.DeleteTorrentTags(hash, []string{strings.Join(tags, ",")})
}

// validTags normalizes tags and rejects names qBittorrent would split: a
// comma separates tags in its API, so "a,b" would become two tags.
func validTags(tags []string) ([]string, error) {
	normalized := normalizeDesiredTags(tags)
	for _, tag := range normalized {
		if strings.Contains(tag, ",") {
			return nil, fmt.Errorf("%w: tag %q must not contain a comma", errors.ErrInvalidInput, tag)
		}
	}
	return normalized, nil
}

// missingTags returns the tags of want that are not in have.
func missingTags(want, have []string) []string {
	missing := make([]string, 0)
	for _, tag := range want {
		if !slices.Contains(have, tag) {
			missing = append(missing, tag)
		}
	}
	return missing
}

func diffTaskTags(current string, desired []string) ([]string, []string) {
	currentList := splitTaskTags(current)
	desiredList := normalizeDesiredTags(desired)

	currentSet := make(map[string]struct{}, len(currentList))
	for _, tag := range currentList {
		currentSet[tag] = struct{}{}
	}

	desiredSet := make(map[string]struct{}, len(desiredList))
	for _, tag := range desiredList {
		desiredSet[tag] = struct{}{}
	}

	tagsToAdd := make([]string, 0)
	for _, tag := range desiredList {
		if _, exists := currentSet[tag]; !exists {
			tagsToAdd = append(tagsToAdd, tag)
		}
	}

	tagsToRemove := make([]string, 0)
	for _, tag := range currentList {
		if _, exists := desiredSet[tag]; !exists {
			tagsToRemove = append(tagsToRemove, tag)
		}
	}

	return tagsToAdd, tagsToRemove
}

func splitTaskTags(tags string) []string {
	if strings.TrimSpace(tags) == "" {
		return []string{}
	}

	result := make([]string, 0)
	seen := make(map[string]struct{})

	for _, tag := range strings.Split(tags, ",") {
		normalized := strings.TrimSpace(tag)
		if normalized == "" {
			continue
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		result = append(result, normalized)
	}

	return result
}

// normalizeDesiredTags trims/dedupes a tag list and enforces scoped-tag
// exclusivity within it (see internal/tagrules): a "key::value" tag is
// exclusive within "key", so if the list holds more than one value for the
// same key, only the last one (in input order) survives. This covers a
// closed desired set on its own - a brand new torrent's tags, or the full
// list SetTags diffs against current - since any conflicting older value
// not repeated in the desired set is naturally dropped by that diff.
func normalizeDesiredTags(tags []string) []string {
	result := make([]string, 0, len(tags))
	seen := make(map[string]struct{}, len(tags))

	for _, tag := range tags {
		normalized := strings.TrimSpace(tag)
		if normalized == "" {
			continue
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		result = append(result, normalized)
	}

	return resolveScopeConflicts(result)
}

// resolveScopeConflicts keeps only the last tag (in input order) for each
// scope key. tags must already be deduplicated - every element is a
// distinct string, so at most one of them equals lastForScope[scope].
func resolveScopeConflicts(tags []string) []string {
	lastForScope := make(map[string]string)
	for _, tag := range tags {
		if scope, ok := tagrules.ScopeOf(tag); ok {
			lastForScope[scope] = tag
		}
	}

	result := make([]string, 0, len(tags))
	for _, tag := range tags {
		scope, ok := tagrules.ScopeOf(tag)
		if !ok || lastForScope[scope] == tag {
			result = append(result, tag)
		}
	}

	return result
}

// AddTags adds tags to one or more torrents (hash may be "h1|h2|...").
// Unlike SetTags it does not diff the full desired state, but it still
// enforces scoped-tag exclusivity: adding a "key::value" tag to a torrent
// that already carries a different value under the same "key" removes
// that old value first (removeConflictingScopedTags), so a torrent can't
// end up holding two values for the same exclusive scope.
func (s *Repository) AddTags(hash string, tags []string) error {
	normalized, err := validTags(tags)
	if err != nil {
		return err
	}
	if len(normalized) == 0 {
		return nil
	}

	if err := s.addTorrentTags(hash, normalized); err != nil {
		return errors.Wrap(err, "failed to add torrent tags")
	}

	if err := s.removeConflictingScopedTags(hash, normalized); err != nil {
		return errors.Wrap(err, "failed to remove conflicting scoped tags")
	}

	return nil
}

// RemoveTags takes tags off one or more torrents (hash may be "h1|h2|...")
// and leaves every other tag alone, unlike SetTags, which rewrites the whole
// set from a snapshot that may be stale by the time it is written.
func (s *Repository) RemoveTags(hash string, tags []string) error {
	normalized, err := validTags(tags)
	if err != nil {
		return err
	}
	if len(normalized) == 0 {
		return nil
	}
	if err := s.removeTorrentTags(hash, normalized); err != nil {
		return errors.Wrap(err, "failed to remove torrent tags")
	}
	return nil
}

// removeConflictingScopedTags strips, per torrent in the "h1|h2|..." batch,
// any current tag whose scope collides with one of the incoming tags but
// whose value differs. It's a no-op (skipping the ListTorrents call
// entirely) unless at least one incoming tag is scoped.
func (s *Repository) removeConflictingScopedTags(hash string, incoming []string) error {
	hasScoped := false
	for _, tag := range incoming {
		if _, ok := tagrules.ScopeOf(tag); ok {
			hasScoped = true
			break
		}
	}
	if !hasScoped {
		return nil
	}

	targeted := make(map[string]struct{})
	for _, h := range strings.Split(hash, "|") {
		if h = strings.TrimSpace(h); h != "" {
			targeted[h] = struct{}{}
		}
	}

	items, err := s.client.ListTorrents(qbt.ListOptions{})
	if err != nil {
		return err
	}

	currentByHash := make(map[string]string, len(targeted))
	for _, item := range items {
		if _, ok := targeted[item.Hash]; ok {
			currentByHash[item.Hash] = item.Tags
		}
	}

	removals := conflictingScopedTagsByHash(currentByHash, incoming)

	// Group hashes that need the exact same tags removed so they can share
	// a single DeleteTorrentTags call instead of one per torrent.
	hashesByTagSet := make(map[string][]string)
	for h, toRemove := range removals {
		slices.Sort(toRemove)
		key := strings.Join(toRemove, ",")
		hashesByTagSet[key] = append(hashesByTagSet[key], h)
	}

	for tagSet, hashes := range hashesByTagSet {
		if err := s.removeTorrentTags(strings.Join(hashes, "|"), strings.Split(tagSet, ",")); err != nil {
			return err
		}
	}

	return nil
}

// conflictingScopedTagsByHash computes, for each hash in currentByHash,
// which of its current tags need removing before the incoming tags are
// added: a current tag conflicts if it shares a scope with an incoming
// tag but has a different value.
func conflictingScopedTagsByHash(currentByHash map[string]string, incoming []string) map[string][]string {
	incomingByScope := make(map[string]string, len(incoming))
	for _, tag := range incoming {
		if scope, ok := tagrules.ScopeOf(tag); ok {
			incomingByScope[scope] = tag
		}
	}
	if len(incomingByScope) == 0 {
		return nil
	}

	result := make(map[string][]string)
	for hash, current := range currentByHash {
		var toRemove []string
		for _, tag := range splitTaskTags(current) {
			scope, ok := tagrules.ScopeOf(tag)
			if !ok {
				continue
			}
			if incomingValue, conflicts := incomingByScope[scope]; conflicts && incomingValue != tag {
				toRemove = append(toRemove, tag)
			}
		}
		if len(toRemove) > 0 {
			result[hash] = toRemove
		}
	}

	return result
}

func (s *Repository) SetCategory(hash string, category string) error {
	normalizedCategory, shouldRemove := normalizeTaskCategory(category)

	if shouldRemove {
		if err := s.client.RemoveCategory(hash); err != nil {
			return errors.Wrap(err, "failed to remove torrent category")
		}
		return nil
	}

	qbitCategory, err := s.matchExistingCategory(normalizedCategory)
	if err != nil {
		return errors.Wrap(err, "failed to resolve torrent category")
	}

	if err := s.client.SetCategory(hash, qbitCategory); err != nil {
		return errors.Wrap(err, "failed to set torrent category")
	}
	return nil
}

// matchExistingCategory returns the qBittorrent category spelling for a name.
// qBittorrent treats category names as case-sensitive when updating torrents,
// while the application matches category names case-insensitively.
func (s *Repository) matchExistingCategory(category string) (string, error) {
	categories, err := s.client.GetCategories()
	if err != nil {
		return "", err
	}

	return matchCategoryName(categories, category), nil
}

func matchCategoryName(categories map[string]qbt.Category, category string) string {
	for mapName, qbitCategory := range categories {
		candidate := qbitCategory.Name
		if candidate == "" {
			candidate = mapName
		}
		if strings.EqualFold(candidate, category) {
			return candidate
		}
	}

	return category
}

func normalizeTaskCategory(category string) (string, bool) {
	normalizedCategory := strings.TrimSpace(category)
	return normalizedCategory, normalizedCategory == ""
}

func (s *Repository) SetShareLimit(hash string, limits entities.TaskShareLimit) error {
	// Default to -2 (use global limit) if InactiveSeedingTimeLimit is not provided (zero value)
	inactiveSeedingTimeLimit := limits.InactiveSeedingTimeLimit
	if inactiveSeedingTimeLimit == 0 {
		inactiveSeedingTimeLimit = -2 // Use global limit by default
	}

	if err := s.client.SetTorrentShareLimit(hash, limits.RatioLimit, limits.SeedingTimeLimit, inactiveSeedingTimeLimit); err != nil {
		return errors.Wrap(err, "failed to set torrent share limit")
	}

	return nil
}

func (s *Repository) SetLocation(hash string, schema schemas.TaskSetLocationSchema) error {
	if err := s.client.SetTorrentLocation(hash, schema.Location); err != nil {
		return errors.Wrap(err, "failed to set torrent location")
	}

	return nil
}

func (s *Repository) Rename(hash string, schema schemas.TaskRenameSchema) error {
	if err := s.client.RenameTorrent(hash, schema.NewName); err != nil {
		return errors.Wrap(err, "failed to rename torrent")
	}

	return nil
}

func ParseMagnetLink(magnetURI string) (*entities.TaskMagnetLink, error) {
	uri, err := qbt.ParseMagnetLink(magnetURI)
	if err != nil {
		return nil, errors.Wrap(err, "failed to parse magnet link")
	}
	if len(uri.Hash) == 32 {
		decoded, err := base32.StdEncoding.DecodeString(strings.ToUpper(uri.Hash))
		if err != nil {
			return nil, errors.Wrap(err, "invalid Base32 torrent hash")
		}
		uri.Hash = hex.EncodeToString(decoded)
	}

	return &entities.TaskMagnetLink{
		Hash:        uri.Hash,
		DisplayName: torrentDisplayName(uri.DisplayName),
		Trackers:    uri.Trackers,
		ExactLength: uri.ExactLength,
		ExactSource: uri.ExactSource,
	}, nil
}

func (s *Repository) SetSuperSeeding(hash string, schema schemas.TaskSuperSeedingSchema) error {
	if err := s.client.SuperSeedingMode(hash, schema.Enabled); err != nil {
		return errors.Wrap(err, "failed to set super seeding mode")
	}

	return nil
}

func (s *Repository) ForceRecheck(hash string) error {
	if err := s.client.ForceRecheck(hash); err != nil {
		return errors.Wrap(err, "failed to force recheck torrent")
	}

	return nil
}

func (s *Repository) ForceReannounce(hash string) error {
	if err := s.client.ForceReannounce(hash); err != nil {
		return errors.Wrap(err, "failed to force reannounce torrent")
	}

	return nil
}

func (s *Repository) SetDownloadLimit(hash string, schema schemas.TaskSetDownloadLimitSchema) error {
	if err := s.client.SetTorrentDownloadLimit(hash, schema.Limit); err != nil {
		return errors.Wrap(err, "failed to set torrent download limit")
	}

	return nil
}

func (s *Repository) SetUploadLimit(hash string, schema schemas.TaskSetUploadLimitSchema) error {
	if err := s.client.SetTorrentUploadLimit(hash, schema.Limit); err != nil {
		return errors.Wrap(err, "failed to set torrent upload limit")
	}

	return nil
}

func (s *Repository) ListFiles(hash string) ([]*entities.TaskFile, error) {
	files, err := s.client.ListTorrentFiles(hash)
	if err != nil {
		return nil, errors.Wrap(err, "failed to list torrent files")
	}

	result := make([]*entities.TaskFile, len(files))
	for i, file := range files {
		result[i] = &entities.TaskFile{
			Index:        file.Index,
			Name:         file.Name,
			Size:         file.Size,
			Progress:     file.Progress,
			Priority:     file.Priority,
			IsSeed:       file.IsSeed,
			PieceRange:   file.PieceRange,
			Availability: file.Availability,
		}
	}

	return result, nil
}

func (s *Repository) SetFilePriority(hash string, schema schemas.TaskSetFilePrioritySchema) error {
	if err := s.client.SetFilePriority(hash, schema.Indexes, *schema.Priority); err != nil {
		return errors.Wrap(err, "failed to set torrent file priority")
	}
	return nil
}

func (s *Repository) ListTrackers(hash string) ([]*entities.TaskTracker, error) {
	trackers, err := s.client.GetTorrentTrackers(hash)
	if err != nil {
		return nil, errors.Wrap(err, "failed to list torrent trackers")
	}

	result := make([]*entities.TaskTracker, len(trackers))
	for i, t := range trackers {
		result[i] = &entities.TaskTracker{
			URL:           t.URL,
			Status:        t.Status,
			Tier:          t.Tier,
			NumPeers:      t.NumPeers,
			NumSeeds:      t.NumSeeds,
			NumLeeches:    t.NumLeeches,
			NumDownloaded: t.NumDownloaded,
			Message:       t.Msg,
		}
	}

	return result, nil
}

// AddTrackers adds one or more trackers to a torrent. Adding a tracker
// that's already present is a no-op on qBittorrent's side.
func (s *Repository) AddTrackers(hash string, urls []string) error {
	if err := s.client.AddTrackers(hash, urls); err != nil {
		return errors.Wrap(err, "failed to add trackers")
	}
	return nil
}

// RemoveTrackers removes one or more trackers from a torrent. Removing a
// tracker that isn't present is a no-op on qBittorrent's side.
func (s *Repository) RemoveTrackers(hash string, urls []string) error {
	if err := s.client.RemoveTrackers(hash, urls); err != nil {
		return errors.Wrap(err, "failed to remove trackers")
	}
	return nil
}

// EditTracker swaps a tracker's URL in place, preserving per-tracker state
// (like tier) that a RemoveTrackers+AddTrackers pair would lose.
func (s *Repository) EditTracker(hash, origURL, newURL string) error {
	if err := s.client.EditTracker(hash, origURL, newURL); err != nil {
		return errors.Wrap(err, "failed to edit tracker")
	}
	return nil
}

// SetQueuePriority reorders a torrent within qBittorrent's download queue.
// action must be one of "top", "up", "down", "bottom" - already validated by
// schemas.TaskSetQueuePrioritySchema's binding tag before reaching here.
func (s *Repository) SetQueuePriority(hash string, action string) error {
	var err error
	switch action {
	case "top":
		err = s.client.TopTorrentsPriority(hash)
	case "up":
		err = s.client.IncreaseTorrentsPriority(hash)
	case "down":
		err = s.client.DecreaseTorrentsPriority(hash)
	case "bottom":
		err = s.client.BottomTorrentsPriority(hash)
	default:
		return fmt.Errorf("unsupported queue priority action: %s", action)
	}
	if err != nil {
		return errors.Wrap(err, "failed to set torrent queue priority")
	}
	return nil
}

func (s *Repository) ListPeers(hash string) ([]*entities.TaskPeer, error) {
	peers, err := s.client.GetTorrentPeers(hash)
	if err != nil {
		return nil, errors.Wrap(err, "failed to list torrent peers")
	}

	result := make([]*entities.TaskPeer, len(peers))
	for i, p := range peers {
		result[i] = &entities.TaskPeer{
			IP:            p.IP,
			Port:          p.Port,
			Client:        p.Client,
			Flags:         p.Flags,
			FlagsDesc:     p.FlagsDesc,
			Connection:    p.Connection,
			Country:       p.Country,
			CountryCode:   p.CountryCode,
			Downloaded:    p.Downloaded,
			DownloadSpeed: p.DownloadSpeed,
			Progress:      p.Progress,
			Uploaded:      p.Uploaded,
			UploadSpeed:   p.UploadSpeed,
			Relevance:     p.Relevance,
		}
	}

	return result, nil
}

func (s *Repository) GetLimits(hash string) (*entities.TaskLimits, error) {
	dlLimit, err := s.client.GetTorrentDownloadLimit(hash)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get torrent download limit")
	}

	upLimit, err := s.client.GetTorrentUploadLimit(hash)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get torrent upload limit")
	}

	// Use GetTorrent (which uses /info endpoint) instead of GetTorrentProperties
	// because /properties doesn't return share limit fields
	torrent, err := s.client.GetTorrent(hash)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get torrent info")
	}

	// Normalize fields: use max_ratio/max_seeding_time if ratio_limit/seeding_time_limit are 0
	ratioLimit := torrent.RatioLimit
	if ratioLimit == 0 && torrent.MaxRatio != 0 {
		ratioLimit = torrent.MaxRatio
	}

	seedingTimeLimit := torrent.SeedingTimeLimit
	if seedingTimeLimit == 0 && torrent.MaxSeedingTime != 0 {
		seedingTimeLimit = torrent.MaxSeedingTime
	}

	return &entities.TaskLimits{
		DownloadLimit:            dlLimit,
		UploadLimit:              upLimit,
		ShareLimit:               torrent.Ratio, // Use current ratio for backward compatibility
		RatioLimit:               ratioLimit,
		SeedingTimeLimit:         seedingTimeLimit,
		InactiveSeedingTimeLimit: torrent.InactiveSeedingTimeLimit,
	}, nil
}

// htmlEntityRef matches a complete HTML character reference. Only these are
// decoded: html.UnescapeString alone would also expand legacy prefixes
// without a semicolon, turning a plain "&timeshift" into "×hift".
var htmlEntityRef = regexp.MustCompile(`&(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{1,31});`)

// torrentDisplayName returns the plain-text name of a torrent. qBittorrent
// keeps the name given when the torrent was added, and magnet links copied
// from web pages often carry an HTML-escaped dn (e.g. "Soul Reaver 1 &amp; 2"),
// so entities are decoded once here for every consumer. It is applied to the
// name and to the magnet link's display_name, which both come from that dn.
func torrentDisplayName(name string) string {
	return strings.TrimSpace(htmlEntityRef.ReplaceAllStringFunc(name, html.UnescapeString))
}

func toTask(item *qbt.TorrentResponse) *entities.Task {
	status := entities.TaskStatuses[constants.UnknownStatus]
	if value, ok := entities.TaskStatuses[item.State]; ok {
		status = value
	}

	active := true
	if slices.Contains(entities.InactiveTaskStates, item.State) {
		active = false
	}

	var completedAt *time.Time
	if item.CompletionOn > 0 {
		completedTime := time.Unix(int64(item.CompletionOn), 0)
		completedAt = &completedTime
	}

	var private *bool
	if value, known := item.IsPrivateTorrent(); known {
		private = &value
	}

	return &entities.Task{
		ID:               item.Hash,
		Private:          private,
		Name:             torrentDisplayName(item.Name),
		Hash:             item.Hash,
		InfoHashV1:       item.InfoHashV1,
		InfoHashV2:       item.InfoHashV2,
		CreatedAt:        time.Unix(int64(item.AddedOn), 0),
		CompletedAt:      completedAt,
		SeedingTime:      nonnegative(item.SeedingTime),
		LastActivity:     torrentTimestamp(item.LastActivity),
		LastSeenComplete: torrentTimestamp(item.LastSeenComplete),
		Category:         item.Category,
		Path:             item.SavePath,
		State:            status,
		Size:             item.Size,
		CompletedBytes:   item.Completed,
		Priority:         item.Priority,
		Ratio:            item.Ratio,
		Progress:         item.Progress * 100,
		Popularity:       item.Popularity,
		MagnetURI:        item.MagnetURI,
		Active:           active,
		MagnetLink: entities.TaskMagnetLink{
			Hash:        item.MagnetLink.Hash,
			DisplayName: torrentDisplayName(item.MagnetLink.DisplayName),
			Trackers:    item.MagnetLink.Trackers,
			ExactLength: item.MagnetLink.ExactLength,
			ExactSource: item.MagnetLink.ExactSource,
		},
		Pairs: entities.TaskPairs{
			SwarmSeeders:  item.NumComplete,
			SwarmLeechers: item.NumIncomplete,
			Seeders:       item.NumSeeds,
			Leechers:      item.NumLeechs,
		},
		SuperSeeding: item.SuperSeeding,
		NumSeeds:     item.NumSeeds,
		Tags:         splitTaskTags(item.Tags),
		Network: entities.TaskNetwork{
			Download: entities.TaskDownload{
				Speed:  item.Dlspeed,
				Amount: item.Downloaded,
			},
			Upload: entities.TaskUpload{
				Speed:  item.Upspeed,
				Amount: item.Uploaded,
			},
		},
		ShareLimits: entities.ShareLimits{
			RatioLimit:               observedLimit(item.ShareLimits.Ratio),
			SeedingTimeLimit:         observedLimit(item.ShareLimits.SeedingTime),
			InactiveSeedingTimeLimit: observedLimit(item.ShareLimits.InactiveSeedingTime),
		},
	}
}

func torrentTimestamp(seconds *int64) *time.Time {
	if seconds == nil || *seconds <= 0 {
		return nil
	}
	timestamp := time.Unix(*seconds, 0).UTC()
	return &timestamp
}

func nonnegative(value *int64) *int64 {
	if value == nil || *value < 0 {
		return nil
	}
	return value
}

func observedLimit[T int | float64](limit *T) *T {
	if limit == nil || *limit < -2 {
		return nil
	}
	return limit
}
