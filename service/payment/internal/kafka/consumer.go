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

	eventCancelledFn  func(context.Context, string) error
	refundRequestedFn func(context.Context, sdomain.RefundRequested) error
	payoutRequestedFn func(context.Context, sdomain.PayoutRequested) error
}

// NewPaymentConsumer creates a new Kafka consumer for payment events.
func NewPaymentConsumer(brokers []string, groupID string, concurrency int) *PaymentConsumer {
	return &PaymentConsumer{brokers: brokers, groupID: groupID, concurrency: concurrency}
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

	startConsumer(
		ctx,
		c.brokers,
		c.groupID,
		c.concurrency,
		"event.cancelled",
		func(ctx context.Context, msg sharedkafka.Message) error {
			var event sdomain.EventCancelled
			if err := json.Unmarshal(msg.Value, &event); err != nil {
				return err
			}
			if c.eventCancelledFn != nil {
				return c.eventCancelledFn(ctx, event.EventID)
			}
			return nil
		},
	)

	startConsumer(
		ctx,
		c.brokers,
		c.groupID,
		c.concurrency,
		sdomain.TopicRefundRequested,
		func(ctx context.Context, msg sharedkafka.Message) error {
			var event sdomain.RefundRequested
			if err := json.Unmarshal(msg.Value, &event); err != nil {
				return err
			}
			if c.refundRequestedFn != nil {
				return c.refundRequestedFn(ctx, event)
			}
			return nil
		},
	)

	startConsumer(
		ctx,
		c.brokers,
		c.groupID,
		c.concurrency,
		sdomain.TopicPayoutRequested,
		func(ctx context.Context, msg sharedkafka.Message) error {
			var event sdomain.PayoutRequested
			if err := json.Unmarshal(msg.Value, &event); err != nil {
				return err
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

func startConsumer(
	ctx context.Context,
	brokers []string,
	groupID string,
	concurrency int,
	topic string,
	handler sharedkafka.Handler,
) {
	time.Sleep(500 * time.Millisecond)
	consumer := sharedkafka.NewConsumer(
		brokers,
		topic,
		groupID,
		sharedkafka.WithConcurrency(concurrency),
	)
	go func() {
		defer consumer.Close()
		_ = consumer.Consume(ctx, handler)
	}()
}

// Close is a no-op.
func (c *PaymentConsumer) Close() error { return nil }
