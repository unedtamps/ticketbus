package kafka

import (
	"errors"
	"fmt"
)

// errPermanent marks an error that retrying cannot fix: a malformed payload,
// an event the domain rejects outright. The consumer sends such a message to
// the dead-letter queue on the first failure instead of spending the retry
// budget on it.
var errPermanent = errors.New("permanent")

// Permanent wraps an error so the consumer dead-letters it immediately.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", errPermanent, err)
}

// IsPermanent reports whether err was marked with Permanent.
func IsPermanent(err error) bool {
	return errors.Is(err, errPermanent)
}
