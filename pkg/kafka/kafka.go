package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"strings"
	"sync"
	"time"

	kafkago "github.com/segmentio/kafka-go"
)

type Producer struct {
	writer *kafkago.Writer
}

func NewProducer(brokers []string) *Producer {
	return &Producer{
		writer: &kafkago.Writer{
			Addr:         kafkago.TCP(brokers...),
			Balancer:     &kafkago.Hash{},
			MaxAttempts:  3,
			BatchSize:    100,
			BatchTimeout: 10 * time.Millisecond,
			WriteTimeout: 10 * time.Second,
			ReadTimeout:  10 * time.Second,
		},
	}
}

func (p *Producer) Produce(
	ctx context.Context,
	topic string,
	key string,
	payload interface{},
) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal kafka message: %w", err)
	}

	msg := kafkago.Message{
		Topic: topic,
		Key:   []byte(key),
		Value: data,
	}

	injectContext(ctx, &msg.Headers)

	if err := p.writer.WriteMessages(ctx, msg); err != nil {
		return fmt.Errorf("failed to write kafka message to %s: %w", topic, err)
	}
	return nil
}

func (p *Producer) Close() error {
	return p.writer.Close()
}

// ProduceRaw sends a message with a pre-encoded value and explicit headers.
// The dead-letter publisher uses it to forward a failed message byte for byte.
func (p *Producer) ProduceRaw(
	ctx context.Context,
	topic, key string,
	value []byte,
	headers []kafkago.Header,
) error {
	msg := kafkago.Message{
		Topic:   topic,
		Key:     []byte(key),
		Value:   value,
		Headers: headers,
	}
	injectContext(ctx, &msg.Headers)

	if err := p.writer.WriteMessages(ctx, msg); err != nil {
		return fmt.Errorf("failed to write kafka message to %s: %w", topic, err)
	}
	return nil
}

// Consumer is a generic Kafka consumer.
//
// One message is in flight per partition: the reader hands messages to a
// per-partition queue, and that partition's worker processes them in order. The
// offset is committed only after the handler succeeded or the message reached
// the dead-letter queue, so a failed message can never be skipped by a later
// commit.
//
// Concurrency comes from the number of partitions, not from goroutines racing
// on one partition. WithConcurrency caps how many partitions are handled at
// once, for bounding database load.
type Consumer struct {
	reader      *kafkago.Reader
	topic       string
	groupID     string
	concurrency int
	retry       RetryPolicy
	dlq         *DLQPublisher
	logger      *slog.Logger
	sleep       func(context.Context, time.Duration) bool
	randFloat   func() float64
}

type ConsumerOption func(*Consumer)

// WithConcurrency caps how many partitions this consumer handles at once.
func WithConcurrency(n int) ConsumerOption {
	return func(c *Consumer) {
		if n < 1 {
			n = 1
		}
		c.concurrency = n
	}
}

func WithRetry(p RetryPolicy) ConsumerOption {
	return func(c *Consumer) { c.retry = p }
}

// WithDLQ routes a message that exhausted its retries to the dead-letter topic.
// Without it, a failed message leaves its offset uncommitted so a restart
// redelivers it.
func WithDLQ(p *DLQPublisher) ConsumerOption {
	return func(c *Consumer) { c.dlq = p }
}

func WithLogger(l *slog.Logger) ConsumerOption {
	return func(c *Consumer) {
		if l != nil {
			c.logger = l
		}
	}
}

func withSleep(f func(context.Context, time.Duration) bool) ConsumerOption {
	return func(c *Consumer) { c.sleep = f }
}

func withRand(f func() float64) ConsumerOption {
	return func(c *Consumer) { c.randFloat = f }
}

func NewConsumer(brokers []string, topic, groupID string, opts ...ConsumerOption) *Consumer {
	c := &Consumer{
		reader: kafkago.NewReader(kafkago.ReaderConfig{
			Brokers:        brokers,
			Topic:          topic,
			GroupID:        groupID,
			MinBytes:       10e3,
			MaxBytes:       10e6,
			CommitInterval: 0,
		}),
		topic:     topic,
		groupID:   groupID,
		retry:     RetryPolicy{}.normalized(),
		logger:    slog.Default(),
		sleep:     sleepCtx,
		randFloat: rand.Float64,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

type Message struct {
	Topic     string
	Key       string
	Value     []byte
	Offset    int64
	Partition int
	Headers   []kafkago.Header
}

// Handler is a function that processes a Kafka message.
//
// The ctx passed in carries the CONSUMER span for this specific message, which
// makes trace.SpanFromContext and logger.*Context calls work as expected. It is
// derived per message rather than being the consumer's root context.
type Handler func(ctx context.Context, msg Message) error

// Consume reads messages and hands them to one ordered worker per partition.
// It blocks until the context is cancelled or the reader fails.
func (c *Consumer) Consume(ctx context.Context, handler Handler) error {
	type partitionQueue struct {
		ch chan Message
	}

	queues := make(map[int]*partitionQueue)
	var wg sync.WaitGroup

	var slots chan struct{}
	if c.concurrency > 0 {
		slots = make(chan struct{}, c.concurrency)
	}

	start := func(partition int) *partitionQueue {
		q := &partitionQueue{ch: make(chan Message, 32)}
		queues[partition] = q
		wg.Add(1)
		go func() {
			defer wg.Done()
			for msg := range q.ch {
				if slots != nil {
					slots <- struct{}{}
				}
				c.handle(ctx, msg, handler)
				if slots != nil {
					<-slots
				}
			}
		}()
		return q
	}

	drain := func() {
		for _, q := range queues {
			close(q.ch)
		}
		wg.Wait()
	}

	for {
		m, err := c.reader.FetchMessage(ctx)
		if err != nil {
			drain()
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("failed to read message: %w", err)
		}

		q := queues[m.Partition]
		if q == nil {
			q = start(m.Partition)
		}
		select {
		case q.ch <- Message{
			Topic:     m.Topic,
			Key:       string(m.Key),
			Value:     m.Value,
			Offset:    m.Offset,
			Partition: m.Partition,
			Headers:   m.Headers,
		}:
		case <-ctx.Done():
			drain()
			return nil
		}
	}
}

func (c *Consumer) handle(ctx context.Context, msg Message, handler Handler) {
	msgCtx, span := startConsumerSpan(ctx, msg)
	defer span.End()

	policy := c.retry.normalized()
	attempts := 0
	var (
		lastErr     error
		firstFailed time.Time
	)
	for {
		attempts++
		lastErr = handler(msgCtx, msg)
		if lastErr == nil {
			c.commit(msg)
			return
		}
		recordConsumerError(span, lastErr)
		if firstFailed.IsZero() {
			firstFailed = time.Now()
		}

		if ctx.Err() != nil {
			return
		}
		if IsPermanent(lastErr) || attempts >= policy.MaxAttempts {
			break
		}
		delay := policy.Delay(attempts, c.randFloat())
		if policy.Budget > 0 && time.Since(firstFailed)+delay > policy.Budget {
			break
		}
		c.logger.Warn("message handling failed, retrying",
			"topic", msg.Topic,
			"partition", msg.Partition,
			"offset", msg.Offset,
			"attempt", attempts,
			"delay", delay,
			"error", lastErr,
		)
		if !c.sleep(ctx, delay) {
			return
		}
	}

	if c.dlq == nil {
		c.logger.Error("message exhausted its retries and no dead-letter topic is configured; partition stalled",
			"topic", msg.Topic,
			"partition", msg.Partition,
			"offset", msg.Offset,
			"attempts", attempts,
			"error", lastErr,
		)
		<-ctx.Done()
		return
	}

	for {
		err := c.dlq.Publish(msgCtx, msg, lastErr, attempts, firstFailed)
		if err == nil {
			c.logger.Error("message dead-lettered",
				"topic", msg.Topic,
				"partition", msg.Partition,
				"offset", msg.Offset,
				"attempts", attempts,
				"error", lastErr,
			)
			c.commit(msg)
			return
		}

		c.logger.Error("dead-letter publish failed; partition stalled, offset not committed",
			"topic", msg.Topic,
			"partition", msg.Partition,
			"offset", msg.Offset,
			"attempts", attempts,
			"error", err,
		)
		if !c.sleep(ctx, policy.MaxDelay) {
			return
		}
	}
}

func (c *Consumer) commit(msg Message) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.reader.CommitMessages(ctx, kafkago.Message{
		Topic:     msg.Topic,
		Partition: msg.Partition,
		Offset:    msg.Offset,
	}); err != nil {
		c.logger.Error("offset commit failed",
			"topic", msg.Topic,
			"partition", msg.Partition,
			"offset", msg.Offset,
			"error", err,
		)
	}
}

func (c *Consumer) Close() error {
	return c.reader.Close()
}

// Defaults for the EnsureTopics retry loop. A KRaft broker accepts TCP
// connections before it has elected a controller, then resets them, so a
// single dial attempt during cluster startup fails for reasons that clear up
// on their own within a few seconds.
const (
	ensureTopicsMaxAttempts = 10
	ensureTopicsMaxWait     = 15 * time.Second
)

func ensureTopicsBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	switch attempt {
	case 1:
		return 250 * time.Millisecond
	case 2:
		return 500 * time.Millisecond
	case 3:
		return time.Second
	case 4:
		return 1500 * time.Millisecond
	default:
		return 2 * time.Second
	}
}

type ensureTopicsRetrier struct {
	attempt     func(broker string) error
	sleep       func(time.Duration)
	maxAttempts int
	maxWait     time.Duration
}

func (r ensureTopicsRetrier) run(brokers []string) error {
	usable := make([]string, 0, len(brokers))
	for _, broker := range brokers {
		if strings.TrimSpace(broker) != "" {
			usable = append(usable, broker)
		}
	}
	if len(usable) == 0 {
		return errors.New("no kafka brokers configured, cannot create topics")
	}

	maxAttempts := r.maxAttempts
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	start := time.Now()
	var lastErr error
	attempts := 0
	for i := 0; i < maxAttempts; i++ {
		broker := usable[i%len(usable)]
		attempts++
		lastErr = r.attempt(broker)
		if lastErr == nil {
			return nil
		}
		if i == maxAttempts-1 {
			break
		}

		delay := ensureTopicsBackoff(attempts)
		if r.maxWait > 0 && time.Since(start)+delay >= r.maxWait {
			break
		}
		if r.sleep != nil {
			r.sleep(delay)
		}
	}

	return fmt.Errorf("gave up after %d attempt(s): %w", attempts, lastErr)
}

func ensureTopicsOnce(broker string, topics []string, partitions, replicas int) error {
	conn, err := kafkago.Dial("tcp", broker)
	if err != nil {
		return fmt.Errorf("failed to dial kafka: %w", err)
	}
	defer func() { _ = conn.Close() }()

	clusterBrokers, err := conn.Brokers()
	if err != nil {
		return fmt.Errorf("failed to list kafka brokers: %w", err)
	}
	if len(clusterBrokers) == 0 {
		return fmt.Errorf("kafka cluster reported no live brokers, cannot create topics")
	}
	if replicas > len(clusterBrokers) {
		replicas = len(clusterBrokers)
	}

	controller, err := conn.Controller()
	if err != nil {
		return fmt.Errorf("failed to get controller: %w", err)
	}

	controllerConn, err := kafkago.Dial(
		"tcp",
		fmt.Sprintf("%s:%d", controller.Host, controller.Port),
	)
	if err != nil {
		return fmt.Errorf("failed to dial controller: %w", err)
	}
	defer func() { _ = controllerConn.Close() }()

	for _, topic := range topics {
		topicConfig := kafkago.TopicConfig{
			Topic:             topic,
			NumPartitions:     partitions,
			ReplicationFactor: replicas,
		}
		if err := controllerConn.CreateTopics(topicConfig); err != nil {
			if errors.Is(err, kafkago.TopicAlreadyExists) {
				continue
			}
			return fmt.Errorf("failed to create topic %s: %w", topic, err)
		}
	}

	return nil
}

// EnsureTopics creates topics if they do not exist.
//
// It retries a transient failure (broker still electing its controller quorum,
// connection reset during startup) a bounded number of times, rotating across
// the configured brokers with a capped backoff, before returning the last
// error. That keeps a service from exiting on a race with cluster startup.
func EnsureTopics(brokers []string, topics []string, partitions, replicas int) error {
	r := ensureTopicsRetrier{
		attempt: func(broker string) error {
			return ensureTopicsOnce(broker, topics, partitions, replicas)
		},
		sleep:       time.Sleep,
		maxAttempts: ensureTopicsMaxAttempts,
		maxWait:     ensureTopicsMaxWait,
	}
	if err := r.run(brokers); err != nil {
		return fmt.Errorf("failed to ensure kafka topics: %w", err)
	}
	return nil
}
