// Package documentlimit owns the raw byte limit for skill compatibility
// documents, including the operands of locked repair operations.
package documentlimit

import (
	"errors"
	"fmt"
)

// MaximumBytes is the raw byte budget shared by parsing, reading and repair.
const MaximumBytes int64 = 1 << 20

// ErrTooLarge classifies a skill document above the supported byte budget.
var ErrTooLarge = errors.New("skill document exceeds supported size")

// LimitError reports the first raw byte count known to exceed the limit.
type LimitError struct {
	limit    int64
	observed int64
}

func (err *LimitError) Error() string {
	if err == nil {
		return ErrTooLarge.Error()
	}
	return fmt.Sprintf(
		"%s: observed=%d limit=%d",
		ErrTooLarge,
		err.observed,
		err.limit,
	)
}

func (err *LimitError) Unwrap() error { return ErrTooLarge }

// Limit returns the configured maximum byte count.
func (err *LimitError) Limit() int64 {
	if err == nil {
		return 0
	}
	return err.limit
}

// Observed returns the first raw byte count known to exceed the limit.
func (err *LimitError) Observed() int64 {
	if err == nil {
		return 0
	}
	return err.observed
}

// CheckSize rejects counts outside the skill document byte budget.
func CheckSize(size int64) error {
	if size < 0 {
		return fmt.Errorf("skill document size must not be negative")
	}
	if size > MaximumBytes {
		return &LimitError{limit: MaximumBytes, observed: size}
	}
	return nil
}
