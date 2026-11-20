package kafka

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

// Dead-letter headers. They carry everything an operator needs to understand
// where a message came from and why it stopped: the origin coordinates, the
// last error, how many attempts were spent, and when the first one failed. The
// payload itself is untouched so a replay is a straight re-produce.
const (
	HeaderOriginTopic     = "dlq.origin.topic"
	HeaderOriginPartition = "dlq.origin.partition"
	HeaderOriginOffset    = "dlq.origin.offset"
	HeaderError           = "dlq.error"
	HeaderAttempts        = "dlq.attempts"
	HeaderFirstFailedAt   = "dlq.first_failed_at"
)

// DeadLetter is the parsed form of a dead-lettered message.
type DeadLetter struct {
	OriginTopic     string
	OriginPartition int
	OriginOffset    int64
	Error           string
	Attempts        int
	FirstFailedAt   time.Time
}

// DLQPublisher writes failed messages to a service's dead-letter topic.
type DLQPublisher struct {
	producer *Producer
	topic    string
}

// NewDLQPublisher creates a publisher for one dead-letter topic.
func NewDLQPublisher(producer *Producer, topic string) *DLQPublisher {
	return &DLQPublisher{producer: producer, topic: topic}
}

// Publish writes origin to the dead-letter topic, preserving its payload and
// key. The caller must not commit origin's offset when this returns an error:
// the message would otherwise be gone from both the topic and the dead-letter
// queue.
func (p *DLQPublisher) Publish(
	ctx context.Context,
	origin Message,
	cause error,
	attempts int,
	firstFailed time.Time,
) error {
	headers := []kafkago.Header{
		{Key: HeaderOriginTopic, Value: []byte(origin.Topic)},
		{Key: HeaderOriginPartition, Value: []byte(strconv.Itoa(origin.Partition))},
		{Key: HeaderOriginOffset, Value: []byte(strconv.FormatInt(origin.Offset, 10))},
		{Key: HeaderError, Value: []byte(errorText(cause))},
		{Key: HeaderAttempts, Value: []byte(strconv.Itoa(attempts))},
		{Key: HeaderFirstFailedAt, Value: []byte(firstFailed.UTC().Format(time.RFC3339Nano))},
	}
	return p.producer.ProduceRaw(ctx, p.topic, origin.Key, origin.Value, headers)
}

// ParseDeadLetter reads the dead-letter headers from a consumed message.
func ParseDeadLetter(msg Message) DeadLetter {
	dl := DeadLetter{
		OriginTopic:   headerValue(msg.Headers, HeaderOriginTopic),
		Error:         headerValue(msg.Headers, HeaderError),
		FirstFailedAt: parseTime(headerValue(msg.Headers, HeaderFirstFailedAt)),
	}
	dl.OriginPartition, _ = strconv.Atoi(headerValue(msg.Headers, HeaderOriginPartition))
	dl.OriginOffset, _ = strconv.ParseInt(headerValue(msg.Headers, HeaderOriginOffset), 10, 64)
	dl.Attempts, _ = strconv.Atoi(headerValue(msg.Headers, HeaderAttempts))
	return dl
}

// RunDLQ consumes a service's dead-letter topic and logs each message with its
// origin and failure. It is quarantine-only: it never re-publishes and never
// dead-letters a dead letter, so a poison message cannot loop.
func RunDLQ(ctx context.Context, logger *slog.Logger, brokers []string, groupID, topic string) {
	consumer := NewConsumer(brokers, topic, groupID, WithLogger(logger))
	defer consumer.Close()

	err := consumer.Consume(ctx, func(_ context.Context, msg Message) error {
		dl := ParseDeadLetter(msg)
		logger.Error("dead letter",
			"origin_topic", dl.OriginTopic,
			"origin_partition", dl.OriginPartition,
			"origin_offset", dl.OriginOffset,
			"key", msg.Key,
			"error", dl.Error,
			"attempts", dl.Attempts,
			"first_failed_at", dl.FirstFailedAt,
			"value_bytes", len(msg.Value),
		)
		return nil
	})
	if err != nil {
		logger.Error("dead letter consumer stopped", "topic", topic, "error", err)
	}
}

func headerValue(headers []kafkago.Header, key string) string {
	for _, h := range headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

func parseTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}
	}
	return t
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
