package manifest

import (
	"context"

	"github.com/isty2e/daem/internal/declaration"
	declarationcodec "github.com/isty2e/daem/internal/declaration/codec"
	declarationnormalize "github.com/isty2e/daem/internal/declaration/normalize"
	"github.com/isty2e/daem/internal/declarationartifact"
	"github.com/isty2e/daem/internal/desired"
	daempaths "github.com/isty2e/daem/internal/paths"
)

// LoadSelected validates the selected manifest and resolves contextual carrier
// sources. InputErrorCause distinguishes input failures from resolution failures.
func LoadSelected(ctx context.Context, paths daempaths.Paths) (desired.Environment, daempaths.Paths, error) {
	environment, err := Load(ctx, paths.ManifestPath)
	if err != nil {
		return desired.Environment{}, daempaths.Paths{}, selectedInputError{cause: err}
	}
	if err := ValidatePlacement(paths, environment); err != nil {
		return desired.Environment{}, daempaths.Paths{}, selectedInputError{cause: err}
	}
	resolved, err := ResolveSelectedCarrierSources(paths, environment)
	if err != nil {
		return desired.Environment{}, daempaths.Paths{}, err
	}
	return resolved, paths.WithCodexHomeOverride(resolved.CodexHome()), nil
}

// DecodePolicy validates the exclusions together with their recipes while
// retaining the source spans needed by the policy editor.
func DecodePolicy(content []byte) (desired.Environment, []declarationcodec.UnmanagedBlock, error) {
	blocks, err := declarationcodec.ScanUnmanagedBlocks(content)
	if err != nil {
		return desired.Environment{}, nil, err
	}
	recipes := content
	if len(blocks) != 0 {
		recipes, err = declarationcodec.RewriteUnmanaged(content, blocks, desired.UnmanagedSet{})
		if err != nil {
			return desired.Environment{}, nil, err
		}
	}
	raw, err := declaration.DecodeManifest(recipes)
	if err != nil {
		return desired.Environment{}, nil, err
	}
	for _, block := range blocks {
		raw.Unmanaged = append(raw.Unmanaged, block.Rows...)
	}
	env, err := declarationnormalize.Manifest(raw)
	return env, blocks, err
}

// LoadSettingPolicy loads the policy for a local setting handoff. No carrier
// source participates in this operation.
func LoadSettingPolicy(ctx context.Context, paths daempaths.Paths) (desired.Environment, daempaths.Paths, error) {
	content, err := declarationartifact.Read(ctx, paths.ManifestPath)
	if err != nil {
		return desired.Environment{}, daempaths.Paths{}, selectedInputError{cause: err}
	}
	env, _, err := DecodePolicy(content)
	if err == nil {
		err = ValidatePlacement(paths, env)
	}
	if err != nil {
		return desired.Environment{}, daempaths.Paths{}, selectedInputError{cause: err}
	}
	return env, paths.WithCodexHomeOverride(env.CodexHome()), nil
}

// Load decodes and normalizes a manifest file.
func Load(ctx context.Context, path string) (desired.Environment, error) {
	content, err := declarationartifact.Read(ctx, path)
	if err != nil {
		return desired.Environment{}, err
	}

	return Decode(content)
}

// Decode decodes and normalizes manifest bytes without expanding resources.
func Decode(content []byte) (desired.Environment, error) {
	if err := declarationartifact.Admit(content); err != nil {
		return desired.Environment{}, err
	}
	raw, err := declaration.DecodeManifest(content)
	if err != nil {
		return desired.Environment{}, err
	}

	normalized, err := declarationnormalize.Manifest(raw)
	if err != nil {
		return desired.Environment{}, err
	}

	return normalized, nil
}
