package output

import "github.com/isty2e/daem/internal/keypath"

// KeyPath identifies a native configuration key independently of its placement.
type KeyPath = keypath.KeyPath

// ErrKeyPathLimitExceeded reports a pointer refused before encoding allocation.
var ErrKeyPathLimitExceeded = keypath.ErrKeyPathLimitExceeded

// ParseKeyPath admits an RFC 6901 JSON Pointer.
func ParseKeyPath(pointer string) (KeyPath, error) {
	return keypath.ParseKeyPath(pointer)
}

// NewKeyPath constructs a path from literal object keys.
func NewKeyPath(keys ...string) (KeyPath, error) {
	return keypath.NewKeyPath(keys...)
}

// NewKeyPathWithinBytes bounds the encoded pointer, not decoded key lengths.
func NewKeyPathWithinBytes(maximumBytes int64, keys ...string) (KeyPath, error) {
	return keypath.NewKeyPathWithinBytes(maximumBytes, keys...)
}
