//go:build integration

package kafka_test

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sharedkafka "github.com/unedtamps/ticketbus/pkg/kafka"
	"github.com/unedtamps/ticketbus/pkg/testinfra"
)

var testInfra *testinfra.Infra

func TestMain(m *testing.M) {
	infra, err := testinfra.Start(context.Background(), "payment")
	if err != nil {
		fmt.Fprintf(os.Stderr, "start infra: %v\n", err)
		os.Exit(1)
	}
	testInfra = infra
	code := m.Run()
	infra.Close(context.Background())
	os.Exit(code)
}

func newTopic(t *testing.T, prefix string) string {
	t.Helper()
	topic := fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	require.NoError(t, sharedkafka.EnsureTopics(testInfra.Brokers, []string{topic}, 1, 1))
	waitForTopic(t, topic)
	return topic
}

// waitForTopic blocks until the broker serves metadata for the topic. Topic
// creation returns before every broker has it, and a produce in that window
// fails with Unknown Topic Or Partition.
func waitForTopic(t *testing.T, topic string) {
	t.Helper()
	conn, err := kafkago.Dial("tcp", testInfra.Brokers[0])
	require.NoError(t, err)
	defer conn.Close()

	deadline := time.Now().Add(30 * time.Second)
	for {
		partitions, err := conn.ReadPartitions(topic)
		if err == nil && len(partitions) > 0 && partitions[0].Leader.Host != "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("topic %s never appeared: %v", topic, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func newConsumer(t *testing.T, topic, group string, retry sharedkafka.RetryPolicy, dlqTopic string) *sharedkafka.Consumer {
	t.Helper()
	opts := []sharedkafka.ConsumerOption{
		sharedkafka.WithConcurrency(1),
		sharedkafka.WithRetry(retry),
	}
	if dlqTopic != "" {
		opts = append(opts, sharedkafka.WithDLQ(sharedkafka.NewDLQPublisher(testInfra.Producer, dlqTopic)))
	}
	return sharedkafka.NewConsumer(testInfra.Brokers, topic, group, opts...)
}

// produce retries the first write to a fresh topic: creation returns before the
// leader is elected, and an early produce fails with Unknown Topic Or Partition.
func produce(t *testing.T, topic, key string, value any) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		err := testInfra.Producer.Produce(context.Background(), topic, key, value)
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("produce to %s never succeeded: %v", topic, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func waitFor(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// TestConsumer_RetriesThenCommits proves a message that fails twice is retried
// in place and committed, and that the partition moves on afterwards.
func TestConsumer_RetriesThenCommits(t *testing.T) {
	topic := newTopic(t, "retry-ok")
	dlqTopic := newTopic(t, "retry-ok-dlq")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	attempts := map[string]int{}
	done := map[string]chan struct{}{"a": make(chan struct{}), "b": make(chan struct{})}

	consumer := newConsumer(t, topic, "retry-ok-group",
		sharedkafka.NewRetryPolicy(5, 1, 10, 2000), dlqTopic)
	go func() {
		_ = consumer.Consume(ctx, func(_ context.Context, msg sharedkafka.Message) error {
			mu.Lock()
			attempts[msg.Key]++
			n := attempts[msg.Key]
			mu.Unlock()
			if msg.Key == "a" && n < 3 {
				return fmt.Errorf("transient failure %d for %s", n, msg.Key)
			}
			select {
			case <-done[msg.Key]:
			default:
				close(done[msg.Key])
			}
			return nil
		})
	}()
	defer consumer.Close()

	produce(t, topic, "a", map[string]string{"n": "1"})
	waitFor(t, done["a"], "message a")
	produce(t, topic, "b", map[string]string{"n": "2"})
	waitFor(t, done["b"], "message b after a committed")

	mu.Lock()
	assert.Equal(t, 3, attempts["a"])
	assert.Equal(t, 1, attempts["b"])
	mu.Unlock()
}

// TestConsumer_ExhaustedMessageGoesToDLQ proves a poison message does not stall
// the partition: it lands in the DLQ with its origin, then the next message is
// handled.
func TestConsumer_ExhaustedMessageGoesToDLQ(t *testing.T) {
	topic := newTopic(t, "retry-dlq")
	dlqTopic := newTopic(t, "retry-dlq-target")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	badAttempts := 0
	good := make(chan struct{})

	consumer := newConsumer(t, topic, "retry-dlq-group",
		sharedkafka.NewRetryPolicy(3, 1, 10, 2000), dlqTopic)
	go func() {
		_ = consumer.Consume(ctx, func(_ context.Context, msg sharedkafka.Message) error {
			if msg.Key == "poison" {
				mu.Lock()
				badAttempts++
				mu.Unlock()
				return fmt.Errorf("boom")
			}
			select {
			case <-good:
			default:
				close(good)
			}
			return nil
		})
	}()
	defer consumer.Close()

	produce(t, topic, "poison", map[string]string{"bad": "true"})
	produce(t, topic, "good", map[string]string{"ok": "true"})

	dl := readDeadLetter(t, dlqTopic)
	assert.Equal(t, topic, dl.OriginTopic)
	assert.Equal(t, "boom", dl.Error)
	assert.Equal(t, 3, dl.Attempts)

	waitFor(t, good, "the message after the poison pill")

	mu.Lock()
	assert.Equal(t, 3, badAttempts, "the retry policy bounds the attempts")
	mu.Unlock()
}

// TestConsumer_PermanentErrorSkipsRetries proves a message marked permanent is
// dead-lettered on its first failure.
func TestConsumer_PermanentErrorSkipsRetries(t *testing.T) {
	topic := newTopic(t, "retry-permanent")
	dlqTopic := newTopic(t, "retry-permanent-dlq")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var attempts atomic.Int32
	consumer := newConsumer(t, topic, "retry-permanent-group",
		sharedkafka.NewRetryPolicy(5, 1, 10, 2000), dlqTopic)
	go func() {
		_ = consumer.Consume(ctx, func(_ context.Context, msg sharedkafka.Message) error {
			attempts.Add(1)
			return sharedkafka.Permanent(fmt.Errorf("malformed payload"))
		})
	}()
	defer consumer.Close()

	produce(t, topic, "bad", map[string]string{"bad": "true"})

	dl := readDeadLetter(t, dlqTopic)
	assert.Equal(t, 1, dl.Attempts)
	assert.Contains(t, dl.Error, "malformed payload")
	assert.Equal(t, int32(1), attempts.Load())
}

// readDeadLetter reads one message from a single-partition topic with a
// standalone reader, so it does not join the service consumer groups.
func readDeadLetter(t *testing.T, topic string) sharedkafka.DeadLetter {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	reader := kafkago.NewReader(kafkago.ReaderConfig{
		Brokers:   testInfra.Brokers,
		Topic:     topic,
		Partition: 0,
		MinBytes:  1,
		MaxBytes:  10e6,
	})
	defer reader.Close()

	msg, err := reader.ReadMessage(ctx)
	require.NoError(t, err, "no dead letter arrived on %s", topic)

	return sharedkafka.ParseDeadLetter(sharedkafka.Message{
		Topic:     msg.Topic,
		Key:       string(msg.Key),
		Value:     msg.Value,
		Offset:    msg.Offset,
		Partition: msg.Partition,
		Headers:   msg.Headers,
	})
}

// TestConsumer_DLQUnavailableStallsThePartition proves the partition does not
// move on while the dead-letter write is failing. Committing a later message
// would commit past the unresolved offset and lose it.
func TestConsumer_DLQUnavailableStallsThePartition(t *testing.T) {
	topic := newTopic(t, "stall")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dlqProducer := sharedkafka.NewProducer(testInfra.Brokers)
	dlq := sharedkafka.NewDLQPublisher(dlqProducer, newTopic(t, "stall-dlq"))
	require.NoError(t, dlqProducer.Close(), "closing the producer makes every publish fail")

	handledGood := make(chan struct{})
	consumer := sharedkafka.NewConsumer(testInfra.Brokers, topic, "stall-group",
		sharedkafka.WithConcurrency(1),
		sharedkafka.WithRetry(sharedkafka.NewRetryPolicy(2, 1, 20, 1000)),
		sharedkafka.WithDLQ(dlq),
	)
	go func() {
		_ = consumer.Consume(ctx, func(_ context.Context, msg sharedkafka.Message) error {
			if msg.Key == "poison" {
				return fmt.Errorf("boom")
			}
			select {
			case <-handledGood:
			default:
				close(handledGood)
			}
			return nil
		})
	}()
	defer consumer.Close()

	produce(t, topic, "poison", map[string]string{"bad": "true"})
	produce(t, topic, "good", map[string]string{"ok": "true"})

	select {
	case <-handledGood:
		t.Fatal("the partition advanced past a message that never reached the dead-letter topic")
	case <-time.After(5 * time.Second):
		// The partition is stalled on the poison message, as intended.
	}
}
