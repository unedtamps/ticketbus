package kafka

import (
	"context"
	"encoding/json"
	"time"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	sharedkafka "github.com/unedtamps/ticketbus/pkg/kafka"
)

// PaymentConsumer implements domain.EventConsumer for payment events.
type PaymentConsumer struct {
	brokers     []string
	groupID     string
	concurrency int
	retry       sharedkafka.RetryPolicy
	dlq         *sharedkafka.DLQPublisher

	eventCancelledFn  func(context.Context, string) error
	refundRequestedFn func(context.Context, sdomain.RefundRequested) error
	payoutRequestedFn func(context.Context, sdomain.PayoutRequested) error
}

// NewPaymentConsumer creates a new Kafka consumer for payment events.
func NewPaymentConsumer(
	brokers []string,
	groupID string,
	concurrency int,
	retry sharedkafka.RetryPolicy,
	dlq *sharedkafka.DLQPublisher,
) *PaymentConsumer {
	return &PaymentConsumer{
		brokers:     brokers,
		groupID:     groupID,
		concurrency: concurrency,
		retry:       retry,
		dlq:         dlq,
	}
}

func (c *PaymentConsumer) OnEventCancelled(
	ctx context.Context,
	fn func(context.Context, string) error,
) {
	c.eventCancelledFn = fn
}

func (c *PaymentConsumer) OnPayoutRequested(
	ctx context.Context,
	fn func(context.Context, sdomain.PayoutRequested) error,
) {
	c.payoutRequestedFn = fn
}

// OnRefundRequested registers the handler for late-payment refund requests.
func (c *PaymentConsumer) OnRefundRequested(
	ctx context.Context,
	fn func(context.Context, sdomain.RefundRequested) error,
) {
	c.refundRequestedFn = fn
}

// Start begins consuming reservation and event lifecycle topics.
func (c *PaymentConsumer) Start(ctx context.Context) error {
	time.Sleep(500 * time.Millisecond)

	c.start(
		ctx,
		"event.cancelled",
		func(ctx context.Context, msg sharedkafka.Message) error {
			var event sdomain.EventCancelled
			if err := json.Unmarshal(msg.Value, &event); err != nil {
				return sharedkafka.Permanent(err)
			}
			if c.eventCancelledFn != nil {
				return c.eventCancelledFn(ctx, event.EventID)
			}
			return nil
		},
	)

	c.start(
		ctx,
		sdomain.TopicRefundRequested,
		func(ctx context.Context, msg sharedkafka.Message) error {
			var event sdomain.RefundRequested
			if err := json.Unmarshal(msg.Value, &event); err != nil {
				return sharedkafka.Permanent(err)
			}
			if c.refundRequestedFn != nil {
				return c.refundRequestedFn(ctx, event)
			}
			return nil
		},
	)

	c.start(
		ctx,
		sdomain.TopicPayoutRequested,
		func(ctx context.Context, msg sharedkafka.Message) error {
			var event sdomain.PayoutRequested
			if err := json.Unmarshal(msg.Value, &event); err != nil {
				return sharedkafka.Permanent(err)
			}
			if c.payoutRequestedFn != nil {
				return c.payoutRequestedFn(ctx, event)
			}
			return nil
		},
	)

	<-ctx.Done()
	return nil
}

// start launches one topic consumer. Each topic gets its own reader and group
// member; the manual commit and retry policy live in pkg/kafka.
func (c *PaymentConsumer) start(ctx context.Context, topic string, handler sharedkafka.Handler) {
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
func (c *PaymentConsumer) Close() error { return nil }
