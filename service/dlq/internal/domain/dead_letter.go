package domain

import (
	"context"
	"errors"
	"time"
)

// Status is the admin-visible state of one dead letter.
type Status string

const (
	StatusPending  Status = "pending"
	StatusReplayed Status = "replayed"
	StatusIgnored  Status = "ignored"
)

// DeadLetter is one message that exhausted its retries in a service consumer.
// The payload is stored byte for byte so a replay does not re-serialize it.
type DeadLetter struct {
	ID              string
	Service         string
	OriginTopic     string
	OriginPartition int
	OriginOffset    int64
	DLQTopic        string
	DLQPartition    int
	DLQOffset       int64
	Key             string
	Payload         []byte
	Error           string
	Attempts        int
	FirstFailedAt   time.Time
	Status          Status
	ReplayCount     int
	ReplayedAt      *time.Time
	ReplayedBy      string
	CreatedAt       time.Time
}

// ListFilter narrows the admin list. Empty fields do not filter.
type ListFilter struct {
	Status      Status
	Service     string
	OriginTopic string
	Limit       int
	Offset      int
}

var (
	ErrNotFound      = errors.New("dead letter not found")
	ErrNotReplayable = errors.New("dead letter is not pending")
)

// Repository persists dead letters and their replay state.
type Repository interface {
	// Insert stores one dead-lettered record. A duplicate DLQ offset is a
	// no-op, so a redelivery cannot create a second row.
	Insert(ctx context.Context, dl *DeadLetter) error
	List(ctx context.Context, filter ListFilter) ([]DeadLetter, error)
	Get(ctx context.Context, id string) (*DeadLetter, error)
	// MarkReplayed moves a pending row to replayed and records who did it.
	MarkReplayed(ctx context.Context, id, actor string) error
	MarkIgnored(ctx context.Context, id, actor string) error
}

// Publisher sends a replayed message back to its origin topic.
type Publisher interface {
	PublishRaw(ctx context.Context, topic, key string, value []byte, headers map[string]string) error
}
