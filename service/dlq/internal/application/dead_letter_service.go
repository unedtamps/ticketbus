package application

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/unedtamps/ticketbus/service/dlq/internal/domain"
)

// Service is the admin use case: browse dead letters and replay or ignore
// them.
type Service struct {
	repo      domain.Repository
	publisher domain.Publisher
	logger    *slog.Logger
}

// NewService creates the admin service.
func NewService(repo domain.Repository, publisher domain.Publisher, logger *slog.Logger) *Service {
	return &Service{repo: repo, publisher: publisher, logger: logger}
}

// List returns dead letters matching the filter.
func (s *Service) List(ctx context.Context, filter domain.ListFilter) ([]domain.DeadLetter, error) {
	return s.repo.List(ctx, filter)
}

// Get returns one dead letter with its payload.
func (s *Service) Get(ctx context.Context, id string) (*domain.DeadLetter, error) {
	return s.repo.Get(ctx, id)
}

// Replay publishes the original payload back to its origin topic and marks the
// row replayed. The publish happens before the status update, so a crash can
// cause a second replay, never a lost one. Every consumer is idempotent per
// aggregate, so a duplicate replay is safe.
func (s *Service) Replay(ctx context.Context, id, actor string) (*domain.DeadLetter, error) {
	dl, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if dl.Status != domain.StatusPending {
		return nil, domain.ErrNotReplayable
	}
	if dl.OriginTopic == "" {
		return nil, fmt.Errorf("dead letter %s has no origin topic", id)
	}
	if actor == "" {
		actor = "admin"
	}

	headers := map[string]string{
		"dlq.replay.count": strconv.Itoa(dl.ReplayCount + 1),
		"dlq.replayed_at":  time.Now().UTC().Format(time.RFC3339Nano),
		"dlq.replayed_by":  actor,
	}
	if err := s.publisher.PublishRaw(ctx, dl.OriginTopic, dl.Key, dl.Payload, headers); err != nil {
		return nil, fmt.Errorf("replay to %s: %w", dl.OriginTopic, err)
	}
	if err := s.repo.MarkReplayed(ctx, id, actor); err != nil {
		return nil, err
	}

	now := time.Now()
	dl.Status = domain.StatusReplayed
	dl.ReplayCount++
	dl.ReplayedAt = &now
	dl.ReplayedBy = actor

	s.logger.Warn(
		"dead letter replayed",
		"id", dl.ID,
		"origin_topic", dl.OriginTopic,
		"dlq_topic", dl.DLQTopic,
		"dlq_offset", dl.DLQOffset,
		"activation", actor,
	)
	return dl, nil
}

// Ignore removes a dead letter from the pending queue without replaying it.
func (s *Service) Ignore(ctx context.Context, id, actor string) error {
	if actor == "" {
		actor = "admin"
	}
	if err := s.repo.MarkIgnored(ctx, id, actor); err != nil {
		return err
	}
	s.logger.Warn("dead letter ignored", "id", id, "actor", actor)
	return nil
}
