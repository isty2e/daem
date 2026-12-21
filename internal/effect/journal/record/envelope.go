package record

import (
	"crypto/sha256"
	"fmt"
)

const (
	FileName               = "journal.json"
	Mode                   = 0o600
	MaximumBytes     int64 = 64 << 20
	MaximumJSONDepth       = 64
	OperationApply         = "apply"

	OrdinaryVersion = 23
	NativeVersion   = 24
)

// Fingerprint identifies exact serialized bytes, not validation or host authority.
func Fingerprint(content []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(content))
}
