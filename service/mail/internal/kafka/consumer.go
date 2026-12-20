package kafka

import (
	"context"
	"encoding/json"
	"time"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	sharedkafka "github.com/unedtamps/ticketbus/pkg/kafka"
)

// MailConsumer consumes the topics the mail service reacts to.
type MailConsumer struct {
	brokers           []string
	groupID           string
	concurrency       int
	retry             sharedkafka.RetryPolicy
	dlq               *sharedkafka.DLQPublisher
	ticketIssuedFn    func(context.Context, sdomain.TicketIssued) error
	eventCancelledFn  func(context.Context, sdomain.EventCancelled) error
	refundCompletedFn func(context.Context, sdomain.RefundCompleted) error
}

// NewMailConsumer creates a new Kafka consumer for mail events.
func NewMailConsumer(
	brokers []string,
	groupID string,
	concurrency int,
	retry sharedkafka.RetryPolicy,
	dlq *sharedkafka.DLQPublisher,
) *MailConsumer {
	return &MailConsumer{
		brokers:     brokers,
		groupID:     groupID,
		concurrency: concurrency,
		retry:       retry,
		dlq:         dlq,
	}
}

// OnTicketIssued registers the handler for e-ticket issuance events.
func (c *MailConsumer) OnTicketIssued(
	ctx context.Context,
	fn func(context.Context, sdomain.TicketIssued) error,
) {
	c.ticketIssuedFn = fn
}

// OnEventCancelled registers the handler for event cancellation notifications.
func (c *MailConsumer) OnEventCancelled(
	ctx context.Context,
	fn func(context.Context, sdomain.EventCancelled) error,
) {
	c.eventCancelledFn = fn
}

// OnRefundCompleted registers the handler for settled refund notices.
func (c *MailConsumer) OnRefundCompleted(
	ctx context.Context,
	fn func(context.Context, sdomain.RefundCompleted) error,
) {
	c.refundCompletedFn = fn
}

// Start begins consuming and blocks until ctx is cancelled.
func (c *MailConsumer) Start(ctx context.Context) error {
	c.start(
		ctx,
		sdomain.TopicTicketIssued,
		func(ctx context.Context, msg sharedkafka.Message) error {
			var event sdomain.TicketIssued
			if err := json.Unmarshal(msg.Value, &event); err != nil {
				return sharedkafka.Permanent(err)
			}
			if c.ticketIssuedFn != nil {
				return c.ticketIssuedFn(ctx, event)
			}
			return nil
		},
	)

	c.start(
		ctx,
		sdomain.TopicEventCancelled,
		func(ctx context.Context, msg sharedkafka.Message) error {
			var event sdomain.EventCancelled
			if err := json.Unmarshal(msg.Value, &event); err != nil {
				return sharedkafka.Permanent(err)
			}
			if c.eventCancelledFn != nil {
				return c.eventCancelledFn(ctx, event)
			}
			return nil
		},
	)

	c.start(
		ctx,
		sdomain.TopicRefundCompleted,
		func(ctx context.Context, msg sharedkafka.Message) error {
			var event sdomain.RefundCompleted
			if err := json.Unmarshal(msg.Value, &event); err != nil {
				return sharedkafka.Permanent(err)
			}
			if c.refundCompletedFn != nil {
				return c.refundCompletedFn(ctx, event)
			}
			return nil
		},
	)

	<-ctx.Done()
	return nil
}

// start launches one topic consumer with the shared retry and dead-letter
// settings.
func (c *MailConsumer) start(ctx context.Context, topic string, handler sharedkafka.Handler) {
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

// Close is a no-op.
func (c *MailConsumer) Close() error { return nil }
