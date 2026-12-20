package live

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/encoding/toml"
	tomlfields "github.com/isty2e/daem/internal/encoding/toml/fields"
	"github.com/isty2e/daem/internal/filesnapshot"
	"github.com/isty2e/daem/internal/output"
	commandhook "github.com/isty2e/daem/internal/realization/aggregate/hook"
)

const maximumCodexInlineConfigBytes int64 = 4 << 20

// ValidateAggregateReadPreconditions checks host-boundary facts that live
// outside an aggregate document before its codec is allowed to observe it.
func ValidateAggregateReadPreconditions(
	ctx context.Context,
	destination output.Destination,
	resolver DestinationResolver,
	read func(context.Context, string, int64) ([]byte, bool, error),
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// This is a private Codex boundary guard, not a generic hook policy.
	configDestination, ok := commandhook.CodexInlineConfigDestination(destination)
	if !ok {
		return nil
	}

	configPath, err := resolver(configDestination)
	if err != nil {
		return err
	}
	if read == nil {
		read = ReadCodexInlineConfigReferent
	}
	wrap := func(err error) error {
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		return fmt.Errorf("observe destination %q: parse %q for Codex inline hooks: %w", destination, configDestination, err)
	}
	unavailable := func(reason observe.DocumentReadUnavailable) error {
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		return observe.UnavailableDocumentPrerequisite{Destination: configDestination, Reason: reason}
	}

	content, exists, err := read(ctx, configPath, maximumCodexInlineConfigBytes)
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	if err != nil {
		if reason := ConfigurationReadUnavailable(err); reason != "" {
			return unavailable(reason)
		}
		return wrap(err)
	}
	if !exists {
		return nil
	}
	if err := tomlsyntax.Admit(ctx, content, tomlsyntax.StandardLimits()); err != nil {
		if errors.Is(err, tomlsyntax.ErrMalformed) {
			return unavailable(observe.DocumentReadMalformed)
		}
		return wrap(err)
	}

	var decoded map[string]any
	metadata, err := tomlfields.DecodeAdmitted(ctx, content, &decoded)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || tomlsyntax.IsStructureLimit(err) {
			return wrap(err)
		}
		return unavailable(observe.DocumentReadMalformed)
	}
	if metadata.IsDefined("hooks") {
		return fmt.Errorf("observe destination %q: unmanaged Codex inline hooks found in %q", destination, configDestination)
	}

	return nil
}

// ReadCodexInlineConfigReferent preserves the read-only hook check's handling
// of a dangling final symlink. Other readers keep their own entry policies.
func ReadCodexInlineConfigReferent(ctx context.Context, path string, maximumBytes int64) ([]byte, bool, error) {
	content, exists, err := filesnapshot.ReadRegularFileReferentContext(ctx, path, maximumBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, ctx.Err()
	}
	return content, exists, err
}

// ConfigurationReadUnavailable classifies failures at the final document
// entry or already scoped by a retained read. Traversal failures,
// cancellation, and budget exhaustion stay with the operation.
func ConfigurationReadUnavailable(err error) observe.DocumentReadUnavailable {
	if retained, ok := err.(observe.DocumentReadUnavailable); ok {
		return retained
	}
	switch {
	case err == filesnapshot.ErrNotRegular:
		return observe.DocumentReadWrongType
	case filesnapshot.IsOpenDenied(err):
		return observe.DocumentReadPermission
	default:
		return ""
	}
}
