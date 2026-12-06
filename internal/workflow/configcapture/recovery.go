package configcapture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/isty2e/daem/internal/declaration"
	declarationcodec "github.com/isty2e/daem/internal/declaration/codec"
	declarationmanifest "github.com/isty2e/daem/internal/declaration/manifest"
	declarationtransaction "github.com/isty2e/daem/internal/declaration/transaction"
	"github.com/isty2e/daem/internal/declarationartifact"
	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/realization/profile"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/recoverygate"
)

type AgentConfigCaptureRecoveryInput struct {
	Paths      daempaths.Paths
	Name       string
	SourcePath string
}

type AgentConfigCaptureRecovery struct {
	input      AgentConfigCaptureRecoveryInput
	barrier    recoverygate.EffectAuthority
	manifest   declarationartifact.MutationTarget
	source     declarationartifact.MutationTarget
	evidence   declarationtransaction.SourceRecovery
	retire     bool
	references []AgentConfigSourceReference
}

func (plan *AgentConfigCaptureRecovery) SourcePath() string       { return plan.input.SourcePath }
func (plan *AgentConfigCaptureRecovery) SourceReferent() string   { return plan.source.Path() }
func (plan *AgentConfigCaptureRecovery) ManifestPath() string     { return plan.input.Paths.ManifestPath }
func (plan *AgentConfigCaptureRecovery) RetiresDeclaration() bool { return plan.retire }

func (plan *AgentConfigCaptureRecovery) Disposition() string {
	return string(plan.evidence.Disposition())
}

func (plan *AgentConfigCaptureRecovery) KnownReferences() []AgentConfigSourceReference {
	return slices.Clone(plan.references)
}

func (plan *AgentConfigCaptureRecovery) Fingerprint() string {
	fields := [][]byte{[]byte("recovery"), []byte(plan.input.Name), []byte(plan.manifest.Path()), []byte(plan.input.SourcePath), []byte(plan.source.Path()), []byte(plan.evidence.Reference().MarkerRevision()), []byte(plan.Disposition())}
	for _, reference := range plan.references {
		fields = append(fields, []byte(reference.Resource), []byte(reference.Path))
	}
	return captureFingerprint(fields...)
}

// InspectAgentConfigCaptureRecovery returns nil only for a clear barrier. Source
// paths come from the invocation or current declaration, never marker contents.
func InspectAgentConfigCaptureRecovery(ctx context.Context, input AgentConfigCaptureRecoveryInput) (*AgentConfigCaptureRecovery, error) {
	if ctx == nil || input.Paths.ManifestPath == "" || input.Name == "" {
		return nil, fmt.Errorf("capture recovery requires selected paths and declaration name")
	}
	barrier, err := recoverygate.NewEffectAuthority(ctx, input.Paths)
	if err != nil {
		return nil, err
	}
	if err := barrier.ValidateFileSetRecovery(ctx); err != nil {
		return nil, err
	}
	observationErr := barrier.Validate(ctx)
	if observationErr == nil {
		return nil, nil
	}
	if !captureFileSet4Candidate(observationErr) {
		return nil, observationErr
	}
	// The generic clear-barrier reader deliberately refuses generation 4. Only
	// the exact-target source adapter below may admit its reference evidence.
	plan := &AgentConfigCaptureRecovery{input: input, barrier: barrier}
	plan.manifest, err = declarationartifact.CaptureMutationTarget(ctx, input.Paths.ManifestPath)
	if err != nil {
		return nil, err
	}
	if _, err := fileset.ReadFileSetReferenceEvidence4(ctx, input.Paths.StateDir, plan.manifest.Path()); err != nil {
		return nil, errors.Join(observationErr, err)
	}
	if input.SourcePath == "" {
		current, exists, err := captureCurrentDeclaration(ctx, input.Paths.ManifestPath, input.Name)
		if err != nil {
			return nil, err
		}
		if exists {
			plan.input.SourcePath, err = localCaptureSourcePath(input.Paths.ManifestRoot, current.Source())
			if err != nil {
				return nil, err
			}
		}
	} else if !filepath.IsAbs(input.SourcePath) {
		plan.input.SourcePath = filepath.Join(input.Paths.ManifestRoot, input.SourcePath)
	}
	if plan.input.SourcePath != "" {
		plan.input.SourcePath = filepath.Clean(plan.input.SourcePath)
		plan.source, err = declarationartifact.CaptureMutationTarget(ctx, plan.input.SourcePath)
		if err != nil {
			return nil, err
		}
		plan.evidence, err = declarationtransaction.InspectSourceTransactionRecovery(ctx, input.Paths.StateDir, plan.manifest, plan.source)
	}
	var targetCount fileset.RecoveryTargetCountError
	if plan.input.SourcePath == "" || errors.As(err, &targetCount) && targetCount.Expected == 2 && targetCount.Recorded == 1 {
		// A retirement has exactly the declaration target, and never restores or
		// overwrites the old source. Its shape is validated below before approval.
		plan.evidence, err = declarationtransaction.InspectSourceRetirementRecovery(ctx, input.Paths.StateDir, plan.manifest)
		plan.retire = true
	}
	if err != nil {
		return nil, errors.Join(observationErr, err)
	}
	if err := plan.validateDeclarationTransition(ctx); err != nil {
		return nil, err
	}
	plan.references, err = plan.qualifyRecoveryPaths(ctx)
	if err != nil {
		return nil, err
	}
	if err := barrier.ValidateFileSetRecovery(ctx); err != nil {
		return nil, err
	}
	return plan, nil
}

func captureFileSet4Candidate(observationErr error) bool {
	gateState := recoverygate.StateOf(observationErr)
	var legacy recoverygate.LegacyUserStateRecoveryError
	return !recoverygate.IsCancellation(observationErr) && !recoverygate.IsGlobalMetadataRefusal(observationErr) &&
		!errors.As(observationErr, &legacy) && gateState.JournalKnown() && gateState.Journal() == "" &&
		gateState.FileSet() == fileset.FileSetFenceInvalidEvidence
}

func captureCurrentDeclaration(ctx context.Context, path, name string) (agentconfig.Config, bool, error) {
	content, err := declarationartifact.Read(ctx, path)
	if err != nil {
		return agentconfig.Config{}, false, err
	}
	return captureDeclaration(content, name)
}

func captureDeclaration(content []byte, name string) (agentconfig.Config, bool, error) {
	if len(content) == 0 {
		return agentconfig.Config{}, false, nil
	}
	environment, err := declarationmanifest.Decode(content)
	if err != nil {
		return agentconfig.Config{}, false, err
	}
	for _, config := range environment.AgentConfigs() {
		if config.ID().Name() == name {
			return config, true, nil
		}
	}
	return agentconfig.Config{}, false, nil
}

func (plan *AgentConfigCaptureRecovery) validateDeclarationTransition(ctx context.Context) error {
	reference := plan.evidence.Reference()
	before, beforeExists := reference.BeforeImage()
	after := reference.AfterImage()
	old, oldExists, err := captureDeclaration(before, plan.input.Name)
	if err != nil {
		return err
	}
	updated, updatedExists, err := captureDeclaration(after, plan.input.Name)
	if err != nil {
		return err
	}
	if plan.retire {
		if !oldExists || updatedExists || old.Ownership() != agentconfig.OwnershipDocument {
			return fmt.Errorf("pending transaction is not the selected whole-document retirement")
		}
		matches, err := declarationcodec.AgentConfigRemoval(old.ID().Name()).MatchesCaptureAfter(before, after)
		if err != nil {
			return err
		}
		if !matches {
			return fmt.Errorf("pending retirement changes other declarations")
		}
		oldSource, err := localCaptureSourcePath(plan.input.Paths.ManifestRoot, old.Source())
		if err != nil {
			return err
		}
		oldTarget, err := declarationartifact.CaptureMutationTarget(ctx, oldSource)
		if err != nil {
			return err
		}
		if oldTarget.Path() == plan.manifest.Path() {
			return ErrAgentConfigCaptureArtifactOverlap
		}
		return nil
	}
	if !updatedExists {
		return fmt.Errorf("pending capture does not declare the selected id")
	}
	selected, err := localCaptureSourcePath(plan.input.Paths.ManifestRoot, updated.Source())
	if err != nil {
		return err
	}
	target, err := declarationartifact.CaptureMutationTarget(ctx, selected)
	if err != nil {
		return err
	}
	if target.Path() != plan.source.Path() || plan.manifest.Path() == plan.source.Path() {
		return fmt.Errorf("pending capture source differs from independently selected target")
	}
	if oldExists {
		if bytes.Equal(before, after) {
			return nil
		}
		expected, err := captureSourceConfig(old, selected)
		if err != nil {
			return err
		}
		matches, err := declarationcodec.AgentConfigReplacement(expected).MatchesCaptureAfter(before, after)
		if err != nil {
			return err
		}
		if !matches {
			return fmt.Errorf("pending capture changes more than the selected source reference")
		}
		return nil
	}
	seed := before
	if !beforeExists {
		seed, err = declarationcodec.RenderImportManifest([]string{string(updated.Target())}, declarationcodec.ImportManifestBody{})
		if err != nil {
			return err
		}
	}
	block, err := declarationcodec.RenderAgentConfigBlock(updated)
	if err != nil {
		return err
	}
	if !bytes.Equal(declaration.AppendDocumentBlock(seed, block), after) {
		return fmt.Errorf("pending capture changes more than the selected initial declaration")
	}
	return nil
}

func (plan *AgentConfigCaptureRecovery) qualifyRecoveryPaths(ctx context.Context) ([]AgentConfigSourceReference, error) {
	budget := physicalwork.NewCaptureBudget(nil)
	var writes []capturePath
	writablePaths := []string{plan.manifest.Path()}
	if !plan.retire {
		writablePaths = append(writablePaths, plan.source.Path())
	}
	for _, path := range writablePaths {
		observed, err := captureReferent(path, budget)
		if err != nil {
			return nil, err
		}
		writes = append(writes, observed)
	}
	paths := plan.input.Paths
	marker, err := fileset.FileSetAuthorityPath(paths.StateDir)
	if err != nil {
		return nil, err
	}
	for _, path := range []string{paths.LockfilePath, paths.StatefilePath, paths.OwnershipRegistryPath, paths.CarrierClaimRegistryPath, paths.SourceCacheDir, paths.RecoveryDir, paths.GlobalMetadataDir(), paths.LegacyUserStateDir, marker} {
		if path == "" {
			continue
		}
		observed, err := captureReferent(path, budget)
		if err != nil {
			return nil, err
		}
		for _, write := range writes {
			if observed.mayOverlap(write) {
				return nil, ErrAgentConfigCaptureArtifactOverlap
			}
		}
	}
	before, _ := plan.evidence.Reference().BeforeImage()
	var references []AgentConfigSourceReference
	for _, content := range [][]byte{before, plan.evidence.Reference().AfterImage()} {
		if len(content) == 0 {
			continue
		}
		environment, err := declarationmanifest.Decode(content)
		if err != nil {
			return nil, err
		}
		for _, config := range environment.AgentConfigs() {
			placement, err := profile.ResolveAgentConfigPlacement(configuration.PlacementInput{Target: config.Target(), Scope: config.Scope(), Path: config.Path(), Ownership: config.Ownership(), Syntax: config.Syntax()})
			if err != nil {
				return nil, err
			}
			host, err := captureHostOutput(paths, placement.Document(), budget)
			if err != nil {
				return nil, err
			}
			observed, err := captureReferent(host, budget)
			if err != nil {
				return nil, err
			}
			if slices.ContainsFunc(writes, observed.mayOverlap) {
				return nil, ErrAgentConfigCaptureArtifactOverlap
			}
		}
		if plan.retire {
			continue
		}
		known, err := captureSourceReferences(ctx, paths, environment, plan.source.Path(), budget)
		if err != nil {
			return nil, err
		}
		for _, reference := range known {
			if !slices.Contains(references, reference) {
				references = append(references, reference)
			}
		}
	}
	return references, nil
}

// ExecuteAgentConfigCaptureRecovery is terminal: it never builds or executes a
// fresh capture, even when recovery rolls back rather than finalizes.
func ExecuteAgentConfigCaptureRecovery(ctx context.Context, plan *AgentConfigCaptureRecovery, approvedFingerprint string) (disposition string, resultErr error) {
	if ctx == nil || plan == nil || approvedFingerprint != plan.Fingerprint() {
		return "", ErrAgentConfigCaptureApproval
	}
	marker, err := fileset.FileSetAuthorityPath(plan.input.Paths.StateDir)
	if err != nil {
		return "", err
	}
	paths := []string{plan.input.Paths.ManifestPath, plan.manifest.Path(), marker}
	if !plan.retire {
		paths = append(paths, plan.input.SourcePath, plan.source.Path())
	}
	for _, reference := range plan.references {
		paths = append(paths, reference.Path)
	}
	domains := plan.barrier.Domains()
	for _, path := range paths {
		for _, effect := range []mutation.PathEffect{mutation.PathEffectDirectoryEntry, mutation.PathEffectReferent} {
			domain, err := mutation.NewLogicalPathDomain(mutation.LogicalPathRequest{Path: path, Access: mutation.AccessExclusive, Effect: effect})
			if err != nil {
				return "", err
			}
			domains = append(domains, domain)
		}
	}
	store, err := mutation.NewStore(plan.input.Paths.DataDir)
	if err != nil {
		return "", err
	}
	leases, err := store.Acquire(ctx, domains...)
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, leases.Release()) }()
	if err := plan.barrier.ValidateFileSetRecovery(ctx); err != nil {
		return "", err
	}
	if err := plan.manifest.Validate(ctx); err != nil {
		return "", err
	}
	if !plan.retire {
		if err := plan.source.Validate(ctx); err != nil {
			return "", err
		}
	}
	if same, err := leases.DomainsMatchCurrent(ctx); err != nil {
		return "", err
	} else if !same {
		return "", mutation.StalePlanError{}
	}
	if err := plan.validateDeclarationTransition(ctx); err != nil {
		return "", err
	}
	known, err := plan.qualifyRecoveryPaths(ctx)
	if err != nil {
		return "", err
	}
	if !slices.Equal(known, plan.references) {
		return "", mutation.StalePlanError{}
	}
	result, err := plan.evidence.Recover(ctx)
	return string(result), err
}
