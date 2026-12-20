package kafka

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	kafkago "github.com/segmentio/kafka-go"

	sharedkafka "github.com/unedtamps/ticketbus/pkg/kafka"
	"github.com/unedtamps/ticketbus/service/dlq/internal/domain"
)

// Ingester turns one dead-lettered Kafka record into a row the admin view can
// show. Duplicate deliveries are absorbed by the repo's unique DLQ offset.
type Ingester struct {
	repo   domain.Repository
	logger *slog.Logger
}

// NewIngester creates the dead-letter ingester.
func NewIngester(repo domain.Repository, logger *slog.Logger) *Ingester {
	return &Ingester{repo: repo, logger: logger}
}

// Handle implements sharedkafka.Handler.
func (i *Ingester) Handle(ctx context.Context, msg sharedkafka.Message) error {
	dl := sharedkafka.ParseDeadLetter(msg)
	if dl.OriginTopic == "" {
		// A record without its origin can never be replayed. Retrying cannot
		// fix it, so park it without blocking the partition.
		i.logger.Error("dead letter without origin topic, dropping",
			"topic", msg.Topic, "partition", msg.Partition, "offset", msg.Offset)
		return nil
	}

	firstFailed := dl.FirstFailedAt
	if firstFailed.IsZero() {
		firstFailed = time.Now()
	}

	rec := &domain.DeadLetter{
		ID:              uuid.NewString(),
		Service:         serviceFromTopic(msg.Topic),
		OriginTopic:     dl.OriginTopic,
		OriginPartition: dl.OriginPartition,
		OriginOffset:    dl.OriginOffset,
		DLQTopic:        msg.Topic,
		DLQPartition:    msg.Partition,
		DLQOffset:       msg.Offset,
		Key:             msg.Key,
		Payload:         msg.Value,
		Error:           dl.Error,
		Attempts:        dl.Attempts,
		FirstFailedAt:   firstFailed,
		Status:          domain.StatusPending,
	}
	if err := i.repo.Insert(ctx, rec); err != nil {
		return err
	}
	i.logger.Warn("dead letter stored",
		"id", rec.ID,
		"origin_topic", rec.OriginTopic,
		"dlq_topic", rec.DLQTopic,
		"dlq_offset", rec.DLQOffset,
	)
	return nil
}

// Publisher adapts the shared producer to domain.Publisher.
type Publisher struct {
	producer *sharedkafka.Producer
}

// NewPublisher creates the replay publisher.
func NewPublisher(producer *sharedkafka.Producer) *Publisher {
	return &Publisher{producer: producer}
}

// PublishRaw sends a replay back to its origin topic, byte for byte.
func (p *Publisher) PublishRaw(
	ctx context.Context,
	topic, key string,
	value []byte,
	headers map[string]string,
) error {
	out := make([]kafkago.Header, 0, len(headers))
	for k, v := range headers {
		out = append(out, kafkago.Header{Key: k, Value: []byte(v)})
	}
	return p.producer.ProduceRaw(ctx, topic, key, value, out)
}

func serviceFromTopic(topic string) string {
	return strings.TrimSuffix(topic, ".dlq")
}
