package releases

import (
	"fmt"
	"sort"
	"sync"

	"example.com/artifacts/internal/clock"
)

type channelState struct {
	seq     int
	history []Release
}

func (c *channelState) current() Release { return c.history[len(c.history)-1] }

// Store holds release channel state per project in memory, safe for concurrent callers.
// Each channel retains up to maxHistory recent entries; sequence numbers remain monotonic after eviction.
type Store struct {
	mu         sync.RWMutex
	now        clock.Clock
	maxHistory int
	channels   map[string]map[string]*channelState
}

// Open creates an empty release store using the given clock and per-channel history bound.
func Open(now clock.Clock, maxHistory int) (*Store, error) {
	if now == nil {
		return nil, fmt.Errorf("releases: a store needs a clock")
	}
	if maxHistory <= 0 {
		maxHistory = DefaultMaxHistory
	}
	if maxHistory > 10000 {
		return nil, fmt.Errorf("%w: maxHistory %d exceeds 10000", ErrInvalid, maxHistory)
	}
	return &Store{now: now, maxHistory: maxHistory, channels: make(map[string]map[string]*channelState)}, nil
}

// SetClock replaces the clock used to timestamp release entries.
func (s *Store) SetClock(now clock.Clock) {
	if now != nil {
		s.mu.Lock()
		s.now = now
		s.mu.Unlock()
	}
}

// Promote advances a project's channel to the requested artifact and records a new sequence entry.
func (s *Store) Promote(req PromoteRequest) (Release, error) {
	if err := req.Validate(); err != nil {
		return Release{}, err
	}
	channel, _ := NormalizeChannel(req.Channel)
	expected := 0
	if req.ExpectedSeq != nil {
		expected = *req.ExpectedSeq
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	existing := s.lookupLocked(req.Project, channel)
	if existing != nil && len(existing.history) > 0 && existing.current().ArtifactID == req.ArtifactID {
		return Release{}, fmt.Errorf("%w: artifact %q is already active in channel %q", ErrConflict, req.ArtifactID, channel)
	}
	entry := Release{
		Project: req.Project, Channel: channel, ArtifactID: req.ArtifactID, Name: req.Name,
		Digest: req.Digest, Bytes: req.Bytes, PromotedBy: req.PromotedBy, Note: req.Note, At: s.now().UTC(),
	}
	return s.appendEntry(req.Project, channel, existing, entry, expected)
}

// PreviewRollback returns the prior entry a rollback request would restore without modifying state.
func (s *Store) PreviewRollback(req RollbackRequest) (Release, error) {
	if err := req.Validate(); err != nil {
		return Release{}, err
	}
	channel, _ := NormalizeChannel(req.Channel)
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, target, err := s.rollbackTargetLocked(req.Project, channel, req.TargetSeq)
	return target, err
}

// Rollback restores a prior entry as a new sequence entry recording RolledBackFrom.
func (s *Store) Rollback(req RollbackRequest) (Release, error) {
	if err := req.Validate(); err != nil {
		return Release{}, err
	}
	channel, _ := NormalizeChannel(req.Channel)
	s.mu.Lock()
	defer s.mu.Unlock()
	ch, target, err := s.rollbackTargetLocked(req.Project, channel, req.TargetSeq)
	if err != nil {
		return Release{}, err
	}
	entry := Release{
		Project: req.Project, Channel: channel, ArtifactID: target.ArtifactID, Name: target.Name,
		Digest: target.Digest, Bytes: target.Bytes, PromotedBy: req.PromotedBy, Note: req.Note,
		RolledBackFrom: ch.seq, At: s.now().UTC(),
	}
	return s.appendEntry(req.Project, channel, ch, entry, 0)
}

func checkExpectedSeq(existing *channelState, channel string, expectedSeq int) error {
	currentSeq := 0
	if existing != nil {
		currentSeq = existing.seq
	}
	if expectedSeq > 0 && currentSeq != expectedSeq {
		return fmt.Errorf("%w: channel %q is at sequence %d, want %d", ErrConflict, channel, currentSeq, expectedSeq)
	}
	return nil
}

func (s *Store) appendEntry(project, channel string, existing *channelState, entry Release, expectedSeq int) (Release, error) {
	if err := checkExpectedSeq(existing, channel, expectedSeq); err != nil {
		return Release{}, err
	}
	if existing == nil {
		if s.channels[project] == nil {
			s.channels[project] = make(map[string]*channelState)
		}
		existing = &channelState{}
		s.channels[project][channel] = existing
	}
	existing.seq++
	entry.Seq = existing.seq
	existing.history = append(existing.history, entry)
	if len(existing.history) > s.maxHistory {
		drop := len(existing.history) - s.maxHistory
		copy(existing.history, existing.history[drop:])
		existing.history = existing.history[:s.maxHistory]
	}
	return entry, nil
}

func (s *Store) rollbackTargetLocked(project, channel string, targetSeq int) (*channelState, Release, error) {
	ch := s.lookupLocked(project, channel)
	if ch == nil || len(ch.history) == 0 {
		return nil, Release{}, fmt.Errorf("%w: channel %q in project %q", ErrNotFound, channel, project)
	}
	if targetSeq == 0 {
		if len(ch.history) < 2 {
			return nil, Release{}, fmt.Errorf("%w: channel %q", ErrNoPrevious, channel)
		}
		return ch, ch.history[len(ch.history)-2], nil
	}
	if targetSeq >= ch.seq {
		return nil, Release{}, fmt.Errorf("%w: cannot roll back channel %q from seq %d to seq %d", ErrConflict, channel, ch.seq, targetSeq)
	}
	for _, entry := range ch.history {
		if entry.Seq == targetSeq {
			return ch, entry, nil
		}
	}
	return nil, Release{}, fmt.Errorf("%w: seq %d in channel %q", ErrNotFound, targetSeq, channel)
}

func (s *Store) lookupLocked(project, channel string) *channelState {
	if s.channels[project] == nil {
		return nil
	}
	return s.channels[project][channel]
}

// Current returns the active release at the head of a project's channel.
func (s *Store) Current(project, rawChannel string) (Release, error) {
	channel, err := NormalizeChannel(rawChannel)
	if err != nil {
		return Release{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	ch := s.lookupLocked(project, channel)
	if ch == nil || len(ch.history) == 0 {
		return Release{}, fmt.Errorf("%w: channel %q in project %q", ErrNotFound, channel, project)
	}
	return ch.current(), nil
}

// List returns the active release of each channel in a project, ordered by channel name.
func (s *Store) List(project string) []Release {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Release, 0, len(s.channels[project]))
	for _, ch := range s.channels[project] {
		if len(ch.history) > 0 {
			out = append(out, ch.current())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Channel < out[j].Channel })
	return out
}

// History returns up to limit recent entries newest-first (all when limit is 0) and the total retained count.
func (s *Store) History(project, rawChannel string, limit int) ([]Release, int, error) {
	channel, err := NormalizeChannel(rawChannel)
	if err != nil {
		return nil, 0, err
	}
	if limit < 0 {
		return nil, 0, fmt.Errorf("%w: limit must not be negative", ErrInvalid)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	ch := s.lookupLocked(project, channel)
	if ch == nil || len(ch.history) == 0 {
		return nil, 0, fmt.Errorf("%w: channel %q in project %q", ErrNotFound, channel, project)
	}
	total, start := len(ch.history), 0
	if limit > 0 && total-limit > 0 {
		start = total - limit
	}
	out := make([]Release, 0, total-start)
	for i := total - 1; i >= start; i-- {
		out = append(out, ch.history[i])
	}
	return out, total, nil
}

// ActiveIDs returns the set of artifact IDs currently active in any channel of project.
func (s *Store) ActiveIDs(project string) map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]bool)
	for _, ch := range s.channels[project] {
		if len(ch.history) > 0 {
			out[ch.current().ArtifactID] = true
		}
	}
	return out
}

// ActiveChannels returns the sorted channel names where artifactID is currently active.
func (s *Store) ActiveChannels(project, artifactID string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var names []string
	for name, ch := range s.channels[project] {
		if len(ch.history) > 0 && ch.current().ArtifactID == artifactID {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}
