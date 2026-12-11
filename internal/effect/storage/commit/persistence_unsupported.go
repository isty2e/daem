//go:build !darwin && !linux

package commit

import (
	"context"
	"fmt"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

// ConfirmFilePersistence has no admitted implementation on this platform.
func ConfirmFilePersistence(ctx context.Context, path string, _ EntryIdentity) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return newFailure(failureUnsupportedGuarantee, phaseUnsupported, path, fmt.Errorf("file persistence confirmation is unsupported"))
}

// ConfirmRootedFilePersistence has no admitted implementation on this platform.
func ConfirmRootedFilePersistence(ctx context.Context, capability rootedpath.CommitCapability, expected EntryIdentity) error {
	if capability != nil {
		defer capability.Close()
	}
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return err
	}
	return ConfirmFilePersistence(ctx, path, expected)
}
