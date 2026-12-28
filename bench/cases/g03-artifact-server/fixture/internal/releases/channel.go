// Package releases tracks named release channels per project, their promotion history,
// optimistic sequence checks, rollback, and active artifact lookups.
package releases

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"example.com/artifacts/internal/clock"
	"example.com/artifacts/internal/ids"
	"example.com/artifacts/internal/notify"
)

var (
	ErrInvalid    = errors.New("releases: invalid request")
	ErrNotFound   = errors.New("releases: not found")
	ErrConflict   = errors.New("releases: conflict with current channel state")
	ErrNoPrevious = errors.New("releases: channel has no previous release")
)

const (
	DefaultMaxHistory = 200
	MaxNoteBytes      = 256
	KindPromoted      = "release.promoted"
	KindRolledBack    = "release.rolled_back"
)

var channelRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// NormalizeChannel trims whitespace, lowercases the name, and validates [a-z][a-z0-9_-]{0,31}.
func NormalizeChannel(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if !channelRe.MatchString(name) {
		return "", fmt.Errorf("%w: channel %q is not a valid channel name", ErrInvalid, raw)
	}
	return name, nil
}

// Release is one immutable promotion or rollback entry in a channel's history.
type Release struct {
	Seq            int       `json:"seq"`
	Project        string    `json:"project"`
	Channel        string    `json:"channel"`
	ArtifactID     string    `json:"artifact_id"`
	Name           string    `json:"name"`
	Digest         string    `json:"digest"`
	Bytes          int64     `json:"bytes"`
	PromotedBy     string    `json:"promoted_by"`
	Note           string    `json:"note,omitempty"`
	RolledBackFrom int       `json:"rolled_back_from,omitempty"`
	At             time.Time `json:"at"`
}

// PromoteRequest describes a promotion of an artifact into a project's channel.
type PromoteRequest struct {
	Project, Channel, ArtifactID, Name, Digest, PromotedBy, Note string
	Bytes                                                        int64
	// ExpectedSeq enforces optimistic concurrency on promotion: when nil, the promotion is
	// unconditional; when provided (including 0 to assert that the channel has no releases yet),
	// promotion fails with ErrConflict if the channel's current sequence does not match.
	ExpectedSeq *int
}

// Validate checks the promotion request.
func (r PromoteRequest) Validate() error {
	if err := validateTarget(r.Project, r.Channel, r.PromotedBy, r.Note); err != nil {
		return err
	}
	if strings.TrimSpace(r.ArtifactID) == "" || strings.TrimSpace(r.Name) == "" || len(r.Digest) != 64 || r.Bytes < 0 {
		return fmt.Errorf("%w: invalid artifact metadata", ErrInvalid)
	}
	if r.ExpectedSeq != nil && *r.ExpectedSeq < 0 {
		return fmt.Errorf("%w: expected_seq %d must not be negative", ErrInvalid, *r.ExpectedSeq)
	}
	return nil
}

// RollbackRequest describes a rollback of a channel to a prior entry.
type RollbackRequest struct {
	Project, Channel, PromotedBy, Note string
	// TargetSeq selects the history entry to restore; 0 selects the immediately preceding entry.
	TargetSeq int
}

// Validate checks the rollback request.
func (r RollbackRequest) Validate() error {
	if err := validateTarget(r.Project, r.Channel, r.PromotedBy, r.Note); err != nil {
		return err
	}
	if r.TargetSeq < 0 {
		return fmt.Errorf("%w: seq %d must not be negative", ErrInvalid, r.TargetSeq)
	}
	return nil
}

func validateTarget(project, channel, promotedBy, note string) error {
	if strings.TrimSpace(project) == "" || strings.TrimSpace(promotedBy) == "" || len(note) > MaxNoteBytes {
		return fmt.Errorf("%w: invalid project, subject, or note", ErrInvalid)
	}
	_, err := NormalizeChannel(channel)
	return err
}

// Notify broadcasts a release event through the server's guarded relay.
func Notify(ctx context.Context, relay *notify.Relay, subs []notify.Subscription, kind string, rel Release) (int, error) {
	if relay == nil || len(subs) == 0 {
		return 0, nil
	}
	detail := fmt.Sprintf("seq=%d artifact=%s name=%s", rel.Seq, rel.ArtifactID, rel.Name)
	if rel.RolledBackFrom > 0 {
		detail = fmt.Sprintf("seq=%d rolled_back_from=%d artifact=%s", rel.Seq, rel.RolledBackFrom, rel.ArtifactID)
	}
	event := notify.Event{
		ID: ids.New(ids.Event), Project: rel.Project, Kind: kind,
		Subject: rel.Channel + ":" + rel.ArtifactID, Detail: detail, At: clock.Format(rel.At),
	}
	fanout, err := relay.Broadcast(ctx, subs, event)
	if errors.Is(err, notify.ErrNotWanted) {
		return 0, nil
	}
	return fanout.Delivered, err
}
