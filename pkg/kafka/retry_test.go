package kafka

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetryPolicy_DelayStaysWithinCeiling(t *testing.T) {
	p := RetryPolicy{
		MaxAttempts: 5,
		BaseDelay:   100 * time.Millisecond,
		MaxDelay:    time.Second,
	}

	cases := []struct {
		attempt int
		ceiling time.Duration
	}{
		{1, 100 * time.Millisecond},
		{2, 200 * time.Millisecond},
		{3, 400 * time.Millisecond},
		{4, 800 * time.Millisecond},
		{5, time.Second},
		{20, time.Second},
	}
	for _, tc := range cases {
		for _, rnd := range []float64{0, 0.5, 0.999999} {
			got := p.Delay(tc.attempt, rnd)
			assert.GreaterOrEqual(t, got, time.Duration(0))
			assert.LessOrEqual(t, got, tc.ceiling,
				"attempt %d rnd %v produced %v", tc.attempt, rnd, got)
		}
	}
}

func TestRetryPolicy_FullJitterUsesTheWholeWindow(t *testing.T) {
	p := RetryPolicy{MaxAttempts: 3, BaseDelay: time.Second, MaxDelay: time.Second}
	assert.Equal(t, time.Duration(0), p.Delay(1, 0))
	assert.Greater(t, p.Delay(1, 0.999999), 900*time.Millisecond)
}

func TestRetryPolicy_NormalizesZeroValue(t *testing.T) {
	p := RetryPolicy{}
	assert.Equal(t, 1, p.normalized().MaxAttempts)
	assert.Equal(t, 200*time.Millisecond, p.normalized().BaseDelay)
	assert.Equal(t, 5*time.Second, p.normalized().MaxDelay)
}

func TestPermanentRoundTrip(t *testing.T) {
	base := errors.New("bad payload")
	wrapped := Permanent(base)
	require.Error(t, wrapped)
	assert.True(t, IsPermanent(wrapped))
	assert.False(t, IsPermanent(base))
	assert.ErrorIs(t, wrapped, base)
	assert.Nil(t, Permanent(nil))
}
