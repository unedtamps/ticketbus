package kafka

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsureTopicsNoBrokers(t *testing.T) {
	err := EnsureTopics(nil, []string{"events"}, 1, 1)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no kafka brokers configured")
}

func TestEnsureTopicsRetrierNoUsableBrokers(t *testing.T) {
	called := false
	r := ensureTopicsRetrier{
		attempt: func(string) error {
			called = true
			return nil
		},
		sleep:       func(time.Duration) {},
		maxAttempts: 3,
		maxWait:     time.Minute,
	}

	err := r.run([]string{"", "   ", "\t"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no kafka brokers configured")
	assert.False(t, called, "no attempt should run without a usable broker")
}

func TestEnsureTopicsRetrierRetriesUntilSuccess(t *testing.T) {
	var brokers []string
	var sleeps []time.Duration
	attempts := 0
	r := ensureTopicsRetrier{
		attempt: func(broker string) error {
			attempts++
			brokers = append(brokers, broker)
			if attempts < 3 {
				return errors.New("read: connection reset by peer")
			}
			return nil
		},
		sleep:       func(d time.Duration) { sleeps = append(sleeps, d) },
		maxAttempts: ensureTopicsMaxAttempts,
		maxWait:     time.Minute,
	}

	require.NoError(t, r.run([]string{"broker:9092"}))
	assert.Equal(t, 3, attempts)
	assert.Equal(t, []string{"broker:9092", "broker:9092", "broker:9092"}, brokers)
	assert.Equal(t, []time.Duration{250 * time.Millisecond, 500 * time.Millisecond}, sleeps)
}

func TestEnsureTopicsRetrierRotatesAcrossBrokers(t *testing.T) {
	var tried []string
	r := ensureTopicsRetrier{
		attempt: func(broker string) error {
			tried = append(tried, broker)
			return errors.New("kafka not ready yet")
		},
		sleep:       func(time.Duration) {},
		maxAttempts: 7,
		maxWait:     time.Minute,
	}

	err := r.run([]string{"b1:9092", "b2:9092", "b3:9092"})
	require.Error(t, err)
	assert.Equal(t, []string{
		"b1:9092", "b2:9092", "b3:9092",
		"b1:9092", "b2:9092", "b3:9092",
		"b1:9092",
	}, tried)
}

func TestEnsureTopicsRetrierSkipsBlankBrokers(t *testing.T) {
	var tried []string
	r := ensureTopicsRetrier{
		attempt: func(broker string) error {
			tried = append(tried, broker)
			return errors.New("boom")
		},
		sleep:       func(time.Duration) {},
		maxAttempts: 2,
		maxWait:     time.Minute,
	}

	require.Error(t, r.run([]string{"", "b1:9092", "  "}))
	assert.Equal(t, []string{"b1:9092", "b1:9092"}, tried)
}

func TestEnsureTopicsRetrierExhaustionReturnsLastError(t *testing.T) {
	first := errors.New("first failure")
	last := errors.New("last failure")
	var sleeps []time.Duration
	attempts := 0
	r := ensureTopicsRetrier{
		attempt: func(string) error {
			attempts++
			if attempts == 1 {
				return first
			}
			return last
		},
		sleep:       func(d time.Duration) { sleeps = append(sleeps, d) },
		maxAttempts: 4,
		maxWait:     time.Minute,
	}

	err := r.run([]string{"broker:9092"})
	require.Error(t, err)
	assert.Equal(t, 4, attempts)
	assert.ErrorIs(t, err, last, "the last error must be preserved")
	assert.NotErrorIs(t, err, first)
	assert.Contains(t, err.Error(), "gave up after 4 attempt(s)")
	assert.Len(t, sleeps, 3, "one wait between each pair of attempts")
}

func TestEnsureTopicsRetrierStopsAtMaxWait(t *testing.T) {
	attempts := 0
	var sleeps []time.Duration
	r := ensureTopicsRetrier{
		attempt: func(string) error {
			attempts++
			return errors.New("still starting")
		},
		sleep:       func(d time.Duration) { sleeps = append(sleeps, d) },
		maxAttempts: 10,
		// Any real elapsed time already exceeds this, so the loop must stop
		// after the first attempt instead of sleeping.
		maxWait: time.Nanosecond,
	}

	require.Error(t, r.run([]string{"broker:9092"}))
	assert.Equal(t, 1, attempts)
	assert.Empty(t, sleeps)
}

func TestEnsureTopicsRetrierDoesNotSleepAfterFinalAttempt(t *testing.T) {
	var sleeps []time.Duration
	r := ensureTopicsRetrier{
		attempt:     func(string) error { return errors.New("boom") },
		sleep:       func(d time.Duration) { sleeps = append(sleeps, d) },
		maxAttempts: 1,
		maxWait:     time.Minute,
	}

	require.Error(t, r.run([]string{"broker:9092"}))
	assert.Empty(t, sleeps)
}

func TestEnsureTopicsBackoffRampsThenCaps(t *testing.T) {
	want := []time.Duration{
		250 * time.Millisecond,
		500 * time.Millisecond,
		time.Second,
		1500 * time.Millisecond,
		2 * time.Second,
		2 * time.Second,
	}
	for i, expected := range want {
		assert.Equal(t, expected, ensureTopicsBackoff(i+1), "attempt %d", i+1)
	}
	assert.Equal(t, 250*time.Millisecond, ensureTopicsBackoff(0))
	assert.Equal(t, 2*time.Second, ensureTopicsBackoff(1000))
}

func TestEnsureTopicsDefaultBudgetAllowsEveryAttempt(t *testing.T) {
	var total time.Duration
	for attempt := 1; attempt < ensureTopicsMaxAttempts; attempt++ {
		total += ensureTopicsBackoff(attempt)
	}
	assert.Less(t, total, ensureTopicsMaxWait,
		"the default wait budget must not truncate the default attempt count")
}

func TestEnsureTopicsExportedWrapperReportsBrokerConfiguration(t *testing.T) {
	// Whitespace-only broker entries must fail fast, without dialing, and the
	// exported entry point must still wrap the error for startup logs.
	err := EnsureTopics([]string{" "}, []string{"events"}, 1, 1)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to ensure kafka topics")
	assert.Contains(t, err.Error(), "no kafka brokers configured")
}
