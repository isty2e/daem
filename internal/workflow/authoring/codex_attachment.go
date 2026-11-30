package authoring

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/observe/codexplugin"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	"github.com/isty2e/daem/internal/assurance/statefile"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/storage/carrierclaim"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/recoverygate"
	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

type CodexAttachmentRequest struct {
	ManifestPath string
	OriginalHome string
	IDs          []string
}

type CodexAttachmentRow struct {
	ID           string
	Plugin       string
	RecordedHome string
	Observation  relationobserve.CorrelationState
	Decision     CodexAttachmentDecision
	Detail       string
}

type CodexAttachmentDecision string

const (
	AttachmentRecordHome      CodexAttachmentDecision = "record_home"
	AttachmentAlreadyAtHome   CodexAttachmentDecision = "already_attached"
	AttachmentDifferentHome   CodexAttachmentDecision = "different_home"
	AttachmentUnfinishedWork  CodexAttachmentDecision = "unfinished_work"
	AttachmentNoExactEvidence CodexAttachmentDecision = "no_exact_evidence"
)

type CodexAttachmentDisclosure struct {
	ManifestPath string
	OriginalHome string
	ObservedHome string
	Rows         []CodexAttachmentRow
}

func (disclosure CodexAttachmentDisclosure) Eligible() bool {
	return len(disclosure.Rows) != 0 && !slices.ContainsFunc(disclosure.Rows, func(row CodexAttachmentRow) bool {
		return row.Decision != AttachmentRecordHome && row.Decision != AttachmentAlreadyAtHome
	})
}

func (disclosure CodexAttachmentDisclosure) AttachCount() int {
	count := 0
	for _, row := range disclosure.Rows {
		if row.Decision == AttachmentRecordHome {
			count++
		}
	}
	return count
}

// PreparedCodexAttachment retains the exact claims and the home to disclose
// before confirmation. Only a newly qualified matching selection may commit.
type PreparedCodexAttachment struct {
	paths    daempaths.Paths
	original codexhostpath.Home
	ids      []string
	leases   mutation.Store
	store    carrierclaim.Store
	baseline codexAttachmentEvidence
}

type codexAttachmentEvidence struct {
	registry   durablecarrier.GlobalCarrierClaims
	home       pathauthority.Reference
	configPath string
	records    []codexAttachmentRecord
}

type codexAttachmentRecord struct {
	claim durablecarrier.ManagedCarrierClaim
	row   CodexAttachmentRow
}

func (record codexAttachmentRecord) sameDecision(other codexAttachmentRecord) bool {
	return record.claim.ExactEqual(other.claim) && record.row.Decision == other.row.Decision
}

func (prepared PreparedCodexAttachment) Disclosure() CodexAttachmentDisclosure {
	rows := make([]CodexAttachmentRow, 0, len(prepared.baseline.records))
	for _, record := range prepared.baseline.records {
		rows = append(rows, record.row)
	}
	return CodexAttachmentDisclosure{
		ManifestPath: prepared.paths.ManifestPath,
		OriginalHome: prepared.original.Locator(),
		ObservedHome: prepared.baseline.home.Locator(),
		Rows:         rows,
	}
}

func PrepareCodexAttachment(ctx context.Context, request CodexAttachmentRequest) (PreparedCodexAttachment, error) {
	var prepared PreparedCodexAttachment
	if ctx == nil {
		return prepared, fmt.Errorf("Codex attachment requires context")
	}
	if err := ctx.Err(); err != nil {
		return prepared, err
	}
	ids, err := codexAttachmentIDs(request.IDs)
	if err != nil {
		return prepared, err
	}
	paths, err := daempaths.Resolve(request.ManifestPath)
	if err != nil {
		return prepared, err
	}
	original, err := codexhostpath.SelectOriginalHome(paths.ManifestRoot, request.OriginalHome)
	if err != nil {
		return prepared, err
	}
	leases, err := mutation.NewStore(paths.DataDir)
	if err != nil {
		return prepared, err
	}
	paths, err = paths.WithDataDir(leases.DataDir())
	if err != nil {
		return prepared, err
	}

	barrier, err := recoverygate.NewEffectAuthority(ctx, paths)
	if err != nil {
		return prepared, err
	}
	if err := barrier.Validate(ctx); err != nil {
		return prepared, err
	}
	store, err := carrierclaim.New(paths.CarrierClaimRegistryPath)
	if err != nil {
		return prepared, err
	}
	prepared = PreparedCodexAttachment{paths: paths, original: original, ids: ids, leases: leases, store: store}
	prepared.baseline, err = prepared.observe(ctx)
	return prepared, err
}

func codexAttachmentIDs(operands []string) ([]string, error) {
	if len(operands) == 0 {
		return nil, fmt.Errorf("select at least one exact extension id")
	}
	ids := make([]string, 0, len(operands))
	for _, operand := range operands {
		id, err := CleanExtensionID(operand)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func (prepared PreparedCodexAttachment) observe(ctx context.Context) (codexAttachmentEvidence, error) {
	var evidence codexAttachmentEvidence
	registry, owner, err := prepared.store.LoadForSelectedAuthority(ctx, prepared.paths.StatefilePath, prepared.paths.ManifestPath)
	if err != nil {
		return evidence, err
	}
	state, err := statefile.LoadOptional(ctx, prepared.paths.StatefilePath)
	if err != nil {
		return evidence, err
	}

	claims, err := selectCodexAttachmentClaims(registry, owner, prepared.ids)
	if err != nil {
		return evidence, err
	}
	evidence.registry = registry
	evidence.records = make([]codexAttachmentRecord, 0, len(claims))
	unfinished := newUnfinishedCodexAttachments(owner, state)
	budget := physicalwork.NewCaptureBudget(nil)
	home, observationErr := codexplugin.ObserveHomeAt(ctx, prepared.original, budget)
	var observation codexplugin.SelectedConfigObservation
	if observationErr == nil {
		evidence.home = home.Reference()
		observation, observationErr = home.ObserveConfig(ctx, nil)
		if observationErr == nil {
			evidence.configPath = observation.ConfigPath()
		}
	}

	for _, claim := range claims {
		row, err := codexAttachmentRow(claim, unfinished, evidence.home, observation, observationErr)
		if err != nil {
			return codexAttachmentEvidence{}, err
		}
		evidence.records = append(evidence.records, codexAttachmentRecord{claim: claim, row: row})
	}
	return evidence, ctx.Err()
}

func selectCodexAttachmentClaims(
	registry durablecarrier.GlobalCarrierClaims,
	owner stateauthority.Authority,
	ids []string,
) ([]durablecarrier.ManagedCarrierClaim, error) {
	byID := make(map[string]durablecarrier.ManagedCarrierClaim, len(ids))
	for _, claim := range registry.ClaimsForOwner(owner) {
		identity := claim.Identity()
		id := identity.RelationSubject().Key()
		if identity.Target() != target.TargetCodex {
			continue
		}
		if _, selected := slices.BinarySearch(ids, id); !selected {
			continue
		}
		if !claim.Owner().ExactEqual(owner) {
			return nil, fmt.Errorf("extension %q belongs to the same statefile via a different manifest; select the recorded manifest %q", id, claim.Owner().ManifestPath())
		}
		if _, duplicate := byID[id]; duplicate {
			return nil, fmt.Errorf("extension %q has more than one Codex claim; no exact record was selected", id)
		}
		byID[id] = claim
	}

	claims := make([]durablecarrier.ManagedCarrierClaim, 0, len(ids))
	for _, id := range ids {
		claim, found := byID[id]
		if !found {
			return nil, fmt.Errorf("extension %q has no settled Codex claim for the selected workspace", id)
		}
		claims = append(claims, claim)
	}
	return claims, nil
}

type unfinishedCodexAttachments struct {
	relations map[topology.SubjectID]struct{}
	plugins   map[topology.SubjectID]struct{}
}

func newUnfinishedCodexAttachments(owner stateauthority.Authority, state durable.Snapshot) unfinishedCodexAttachments {
	work := unfinishedCodexAttachments{
		relations: make(map[topology.SubjectID]struct{}),
		plugins:   make(map[topology.SubjectID]struct{}),
	}
	record := func(candidate stateauthority.Authority, identity durablecarrier.ManagedCarrierIdentity) {
		if candidate.Equal(owner) && identity.Target() == target.TargetCodex {
			work.relations[identity.RelationSubject()] = struct{}{}
			work.plugins[identity.CarrierSubject()] = struct{}{}
		}
	}
	for _, pending := range state.PendingCarrierInstalls() {
		record(pending.Owner(), pending.Identity())
	}
	for _, pending := range state.PendingCarrierRemovals() {
		record(pending.Owner(), pending.Identity())
	}
	return work
}

func (work unfinishedCodexAttachments) overlaps(identity durablecarrier.ManagedCarrierIdentity) bool {
	_, relation := work.relations[identity.RelationSubject()]
	_, plugin := work.plugins[identity.CarrierSubject()]
	return relation || plugin
}

func codexAttachmentRow(
	claim durablecarrier.ManagedCarrierClaim,
	unfinished unfinishedCodexAttachments,
	home pathauthority.Reference,
	observation codexplugin.SelectedConfigObservation,
	observationErr error,
) (CodexAttachmentRow, error) {
	identity := claim.Identity()
	row := CodexAttachmentRow{
		ID:           identity.RelationSubject().Key(),
		Plugin:       identity.Carrier().Source().Ref(),
		RecordedHome: claim.CodexHome().Locator(),
	}
	if observationErr == nil {
		key, err := relationobserve.NewCorrelationKey(identity.RelationSubject(), identity.ExpectedRelation())
		if err != nil {
			return row, err
		}
		var relation relationobserve.CorrelationResult
		relation, observationErr = observation.Correlate(key)
		row.Observation = relation.State()
	}
	if observationErr != nil {
		var unavailable codexplugin.InventoryUnavailable
		if !errors.As(observationErr, &unavailable) {
			return row, observationErr
		}
		row.Observation = relationobserve.StateUnavailableEvidence
		row.Detail = observationErr.Error()
	}

	switch {
	case durablecarrier.CodexHomeQualifies(claim.CodexHome(), home):
		row.Decision = AttachmentAlreadyAtHome
	case !claim.CodexHome().IsZero() && !home.IsZero():
		row.Decision = AttachmentDifferentHome
	case !claim.CodexHome().IsZero() || row.Observation == relationobserve.StateUnavailableEvidence:
		row.Decision = AttachmentNoExactEvidence
	case unfinished.overlaps(identity):
		row.Decision = AttachmentUnfinishedWork
	case row.Observation != relationobserve.StateExactCorrelation:
		row.Decision = AttachmentNoExactEvidence
	default:
		row.Decision = AttachmentRecordHome
	}
	return row, nil
}

// Commit requires consent to the previously disclosed attachment. No leases
// are held while the caller decides; recheck the selected facts under leases.
func (prepared PreparedCodexAttachment) Commit(ctx context.Context) (resultErr error) {
	plan := prepared.Disclosure()
	if !plan.Eligible() {
		return fmt.Errorf("the selected Codex claims are not eligible for attachment")
	}
	if plan.AttachCount() == 0 {
		return nil
	}

	barrier, err := recoverygate.NewEffectAuthority(ctx, prepared.paths)
	if err != nil {
		return err
	}
	domains, err := prepared.domains(barrier.Domains())
	if err != nil {
		return err
	}
	lease, err := prepared.leases.Acquire(ctx, domains...)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, lease.Release()) }()

	if err := barrier.Validate(ctx); err != nil {
		return err
	}
	current, err := prepared.observe(ctx)
	if err != nil {
		return err
	}
	if !prepared.baseline.home.Equal(current.home) ||
		!slices.EqualFunc(prepared.baseline.records, current.records, codexAttachmentRecord.sameDecision) {
		return fmt.Errorf("the selected Codex claims or their observation changed; review a new attachment")
	}
	matches, err := lease.DomainsMatchCurrent(ctx)
	if err != nil {
		return err
	}
	if !matches {
		return mutation.StaleSnapshotError{}
	}
	var attachments []durablecarrier.ManagedCarrierClaim
	for _, record := range current.records {
		if record.row.Decision == AttachmentRecordHome {
			attachments = append(attachments, record.claim)
		}
	}
	return prepared.store.AttachCodexHomeIfCurrent(ctx, current.registry, attachments, current.home)
}

func (prepared PreparedCodexAttachment) domains(domains []mutation.Domain) ([]mutation.Domain, error) {
	for _, path := range []struct {
		path   string
		access mutation.AccessMode
	}{
		{prepared.paths.StatefilePath, mutation.AccessShared},
		{prepared.paths.CarrierClaimRegistryPath, mutation.AccessExclusive},
		{prepared.baseline.configPath, mutation.AccessShared},
	} {
		for _, effect := range []mutation.PathEffect{mutation.PathEffectDirectoryEntry, mutation.PathEffectReferent} {
			domain, err := mutation.NewLogicalPathDomain(mutation.LogicalPathRequest{Path: path.path, Access: path.access, Effect: effect})
			if err != nil {
				return nil, err
			}
			domains = append(domains, domain)
		}
	}
	return domains, nil
}
