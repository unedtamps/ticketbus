//go:build integration

// Package integration proves the DLQ admin pipeline against real Postgres and
// Kafka: a dead letter is stored once, listed, and replayed byte for byte to
// its origin topic.
package integration

import (
	"context"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sharedkafka "github.com/unedtamps/ticketbus/pkg/kafka"
	"github.com/unedtamps/ticketbus/pkg/log"
	"github.com/unedtamps/ticketbus/pkg/testinfra"
	"github.com/unedtamps/ticketbus/service/dlq/internal/application"
	"github.com/unedtamps/ticketbus/service/dlq/internal/domain"
	dlqkafka "github.com/unedtamps/ticketbus/service/dlq/internal/kafka"
	"github.com/unedtamps/ticketbus/service/dlq/internal/postgres"
)

func TestDeadLetter_IngestDedupeAndReplay(t *testing.T) {
	ctx := context.Background()
	infra, err := testinfra.Start(ctx, "dlq")
	require.NoError(t, err)
	defer infra.Close(ctx)

	logger := log.New("dlq-service", "error")
	repo := postgres.NewDeadLetterRepo(infra.Pool)
	ingester := dlqkafka.NewIngester(repo, logger)

	payload := []byte(`{"booking_id":"booking-1","transaction_id":"txn-1"}`)
	msg := sharedkafka.Message{
		Topic:     "payment.dlq",
		Key:       "booking-1",
		Value:     payload,
		Partition: 0,
		Offset:    7,
		Headers: []kafkago.Header{
			{Key: sharedkafka.HeaderOriginTopic, Value: []byte("payment.completed")},
			{Key: sharedkafka.HeaderOriginPartition, Value: []byte("0")},
			{Key: sharedkafka.HeaderOriginOffset, Value: []byte("42")},
			{Key: sharedkafka.HeaderError, Value: []byte("boom")},
			{Key: sharedkafka.HeaderAttempts, Value: []byte("5")},
			{Key: sharedkafka.HeaderFirstFailedAt, Value: []byte(time.Now().UTC().Format(time.RFC3339Nano))},
		},
	}

	require.NoError(t, ingester.Handle(ctx, msg))
	// A redelivery of the same DLQ record must not create a second row.
	require.NoError(t, ingester.Handle(ctx, msg))

	rows, err := repo.List(ctx, domain.ListFilter{})
	require.NoError(t, err)
	require.Len(t, rows, 1)

	row := rows[0]
	assert.Equal(t, "payment", row.Service)
	assert.Equal(t, "payment.completed", row.OriginTopic)
	assert.Equal(t, int64(42), row.OriginOffset)
	assert.Equal(t, payload, row.Payload)
	assert.Equal(t, "boom", row.Error)
	assert.Equal(t, domain.StatusPending, row.Status)

	producer := sharedkafka.NewProducer(infra.Brokers)
	defer producer.Close()
	svc := application.NewService(repo, dlqkafka.NewPublisher(producer), logger)

	replayed, err := svc.Replay(ctx, row.ID, "admin-1")
	require.NoError(t, err)
	assert.Equal(t, domain.StatusReplayed, replayed.Status)
	assert.Equal(t, 1, replayed.ReplayCount)

	reader := kafkago.NewReader(kafkago.ReaderConfig{
		Brokers:   infra.Brokers,
		Topic:     "payment.completed",
		Partition: 0,
		MinBytes:  1,
		MaxBytes:  10e6,
	})
	defer reader.Close()

	readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	m, err := reader.ReadMessage(readCtx)
	require.NoError(t, err)

	assert.Equal(t, "booking-1", string(m.Key))
	assert.Equal(t, payload, m.Value)
	assert.Equal(t, "1", headerValue(m.Headers, "dlq.replay.count"))
	assert.Equal(t, "admin-1", headerValue(m.Headers, "dlq.replayed_by"))
}

func headerValue(headers []kafkago.Header, key string) string {
	for _, h := range headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}
