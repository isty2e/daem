package selectedwork

import (
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/fileset"
	"github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/workmeasure"
	ownershipstore "github.com/isty2e/daem/internal/output/ownership/store"
)

func (w Estimate) requireBudget(budget *physicalwork.Budget) error {
	if w.root == "" || budget == nil {
		return fmt.Errorf("selected recovery requires a measured record and an operation budget")
	}
	return nil
}

// ReserveInvocation projects the full recovery on a scratch budget before publication.
func (w Estimate) ReserveInvocation(budget *physicalwork.Budget) error {
	if err := w.requireBudget(budget); err != nil {
		return err
	}
	census, err := fileset.MaximumFenceCensusWork(filepath.Dir(w.root), physicalwork.MaximumPhysicalPathDepth)
	if err != nil {
		return err
	}
	// Planning, leased replan and terminal reporting inspect the file-set fence.
	// Planning and replan also read the protection registry.
	for range 3 {
		if err := budget.AdmitPhysicalWork(census.PathComponents, census.Entries, census.Bytes); err != nil {
			return err
		}
	}
	for range 2 {
		if err := ownershipstore.ReserveProtectionRegistryPayload(budget); err != nil {
			return err
		}
	}
	return w.reserve(budget, false)
}

// RequireRemaining checks live headroom without spending it, after assessment.
func (w Estimate) RequireRemaining(budget *physicalwork.Budget) error {
	if err := w.requireBudget(budget); err != nil {
		return err
	}
	return budget.CheckPhysicalCapacity(func(probe *physicalwork.Budget) error {
		return w.reserve(probe, true)
	})
}

func (w Estimate) reserve(budget *physicalwork.Budget, alreadyQualified bool) error {
	if err := w.reserveRetirement(budget); err != nil {
		return err
	}

	open := w.imageDirectory()
	var digest observation
	digest.add(w.images, observation{paths: w.imagePathWork, entries: 1})
	digest.bytes = w.tree.Bytes() - w.recordBytes

	var total observation
	if !alreadyQualified {
		// Initial disclosure and leased replan each verify host and images.
		total.add(2, w.scan)
		total.add(2, open)
		total.add(2, digest)
	}
	// Qualified reassessment, undo acquisition, terminal verification and
	// retained-failure diagnosis. The last requires an independent image read.
	total.add(4, w.scan)
	total.add(4+w.placements, open)
	total.add(1, digest)
	total.add(1, w.write)
	total.add(w.beforeImages, observation{paths: w.imagePathWork})
	total.add(12+w.placements, observation{paths: w.imagePathWork})
	return budget.AdmitPhysicalWork(total.paths, total.entries, total.bytes)
}

func (w Estimate) reserveRetirement(budget *physicalwork.Budget) error {
	rootWork := 2 * components(w.root)
	if err := budget.AdmitRetirementDirectoryObservation(w.tree); err != nil {
		return err
	}
	if err := budget.ReserveImmutableActiveRetirementTree(w.tree, w.recordBytes, rootWork); err != nil {
		return err
	}

	// The prepared and finalizing control records share the same retirement
	// schedule regardless of how many selected images were published.
	if err := budget.ReserveRetirementArtifactWork(w.control); err != nil {
		return err
	}
	if err := budget.ReserveRetirementDirectoryPasses(w.control, 3); err != nil {
		return err
	}
	if err := budget.ReserveRetirementRootedCleanup(w.control, rootWork); err != nil {
		return err
	}
	controlFile, err := workmeasure.NewArtifactWork(0, w.control.Bytes())
	if err != nil {
		return err
	}
	return budget.ReserveRetirementFilePasses(controlFile, 2)
}

func (w Estimate) imageDirectory() observation {
	return observation{paths: w.imagePathWork, entries: 2*w.images + 2, bytes: w.recordBytes}
}

// ReserveUndoContinuation transfers separate undo and final-verification
// budgets after fresh assessment and before the first compensation write.
func (w Estimate) ReserveUndoContinuation(budget *physicalwork.Budget) (*physicalwork.Budget, *physicalwork.Budget, error) {
	if err := w.requireBudget(budget); err != nil {
		return nil, nil, err
	}
	open := w.imageDirectory()
	undo := w.scan
	undo.add(w.placements, open)
	undo.add(1, w.write)
	undo.add(w.beforeImages, observation{paths: w.imagePathWork})

	terminal := w.scan
	terminal.add(1, open)
	terminal.add(12+w.placements, observation{paths: w.imagePathWork})

	forward, err := invocationWork(undo)
	if err != nil {
		return nil, nil, err
	}
	safety, err := invocationWork(terminal)
	if err != nil {
		return nil, nil, err
	}
	reservation, err := budget.ReserveInvocation(forward, safety)
	if err != nil {
		return nil, nil, err
	}
	return reservation.Take()
}

func invocationWork(w observation) (physicalwork.InvocationWork, error) {
	if w.paths < 0 || w.paths > filesystem.MaximumPhysicalPathComponentVisits {
		return physicalwork.InvocationWork{}, fmt.Errorf("selected invocation path work exceeds operation capacity")
	}
	artifact, err := workmeasure.NewArtifactWork(w.entries, w.bytes)
	if err != nil {
		return physicalwork.InvocationWork{}, err
	}
	var charges []int
	for left := w.paths; left > 0; {
		charge := min(left, physicalwork.MaximumPhysicalPathDepth)
		charges = append(charges, charge)
		left -= charge
	}
	return physicalwork.NewInvocationWork(charges, artifact)
}
