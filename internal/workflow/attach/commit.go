package attach

import (
	"context"
	"errors"
	"fmt"
	"slices"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/recoverygate"
)

// Commit requires consent to the previously disclosed attachment. No leases
// are held while the caller decides; recheck the selected facts under leases.
func (prepared Prepared) Commit(ctx context.Context) (resultErr error) {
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
		!slices.EqualFunc(prepared.baseline.records, current.records, record.sameDecision) {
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
		if record.row.Decision == RecordHome {
			attachments = append(attachments, record.claim)
		}
	}
	return prepared.store.AttachCodexHomeIfCurrent(ctx, current.registry, attachments, current.home)
}

func (prepared Prepared) domains(domains []mutation.Domain) ([]mutation.Domain, error) {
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
