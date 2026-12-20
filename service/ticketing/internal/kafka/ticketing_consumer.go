package kafka

import (
	"context"
	"encoding/json"
	"time"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	sharedkafka "github.com/unedtamps/ticketbus/pkg/kafka"
)

// TicketingConsumer implements domain.EventConsumer using Kafka.
type TicketingConsumer struct {
	brokers     []string
	groupID     string
	concurrency int
	retry       sharedkafka.RetryPolicy
	dlq         *sharedkafka.DLQPublisher

	paymentCompletedFn func(context.Context, string, string) error
	paymentFailedFn    func(context.Context, string) error
	eventCancelledFn   func(context.Context, string) error
	payoutCompletedFn  func(context.Context, sdomain.PayoutCompleted) error
}

// NewTicketingConsumer creates a new Kafka consumer for payment events.
func NewTicketingConsumer(
	brokers []string,
	groupID string,
	concurrency int,
	retry sharedkafka.RetryPolicy,
	dlq *sharedkafka.DLQPublisher,
) *TicketingConsumer {
	return &TicketingConsumer{
		brokers:     brokers,
		groupID:     groupID,
		concurrency: concurrency,
		retry:       retry,
		dlq:         dlq,
	}
}

func (c *TicketingConsumer) OnPaymentCompleted(ctx context.Context, fn func(context.Context, string, string) error) {
	c.paymentCompletedFn = fn
}

func (c *TicketingConsumer) OnPaymentExpired(ctx context.Context, fn func(context.Context, string) error) {
	c.paymentFailedFn = fn
}

func (c *TicketingConsumer) OnEventCancelled(ctx context.Context, fn func(context.Context, string) error) {
	c.eventCancelledFn = fn
}

func (c *TicketingConsumer) OnPayoutCompleted(ctx context.Context, fn func(context.Context, sdomain.PayoutCompleted) error) {
	c.payoutCompletedFn = fn
}

// Start begins consuming from all relevant topics.
func (c *TicketingConsumer) Start(ctx context.Context) error {
	c.start(ctx, "payment.completed", func(ctx context.Context, msg sharedkafka.Message) error {
		var event sdomain.PaymentCompleted
		if err := json.Unmarshal(msg.Value, &event); err != nil {
			return sharedkafka.Permanent(err)
		}
		if c.paymentCompletedFn != nil {
			return c.paymentCompletedFn(ctx, event.BookingID, event.TransactionID)
		}
		return nil
	})

	c.start(ctx, "payment.expired", func(ctx context.Context, msg sharedkafka.Message) error {
		var event sdomain.PaymentExpired
		if err := json.Unmarshal(msg.Value, &event); err != nil {
			return sharedkafka.Permanent(err)
		}
		if c.paymentFailedFn != nil {
			return c.paymentFailedFn(ctx, event.BookingID)
		}
		return nil
	})

	c.start(ctx, "event.cancelled", func(ctx context.Context, msg sharedkafka.Message) error {
		var event sdomain.EventCancelled
		if err := json.Unmarshal(msg.Value, &event); err != nil {
			return sharedkafka.Permanent(err)
		}
		if c.eventCancelledFn != nil {
			return c.eventCancelledFn(ctx, event.EventID)
		}
		return nil
	})

	c.start(ctx, sdomain.TopicPayoutCompleted, func(ctx context.Context, msg sharedkafka.Message) error {
		var event sdomain.PayoutCompleted
		if err := json.Unmarshal(msg.Value, &event); err != nil {
			return sharedkafka.Permanent(err)
		}
		if c.payoutCompletedFn != nil {
			return c.payoutCompletedFn(ctx, event)
		}
		return nil
	})

	<-ctx.Done()
	return nil
}

// Close is a no-op; consumers shut down when context is cancelled.
func (c *TicketingConsumer) Close() error { return nil }

func (c *TicketingConsumer) start(ctx context.Context, topic string, handler sharedkafka.Handler) {
	// kafka-go runs every Reader as its own member of the consumer group.
	// Creating a service's topic readers at the same instant makes the joins
	// race, and the group can settle with readers that never receive an
	// assignment. Start them one at a time.
	time.Sleep(500 * time.Millisecond)
	consumer := sharedkafka.NewConsumer(
		c.brokers,
		topic,
		c.groupID,
		sharedkafka.WithConcurrency(c.concurrency),
		sharedkafka.WithRetry(c.retry),
		sharedkafka.WithDLQ(c.dlq),
	)
	go func() {
		defer consumer.Close()
		_ = consumer.Consume(ctx, handler)
	}()
}
