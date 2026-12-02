// Package selectedcapture publishes recovery journals from qualified file and skill plans.
package selectedcapture

import (
	"context"
	"fmt"
	"io"
	"math"
	"path/filepath"

	"github.com/isty2e/daem/internal/effect/execute/selectedfile"
	"github.com/isty2e/daem/internal/effect/execute/selectedskill"
	"github.com/isty2e/daem/internal/effect/journal/inventory"
	"github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/selectedwork"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
)

// Options borrows the operation entry and work budget under the
// caller's recovery exclusion. Only the journal tree is published.
type Options struct {
	RecoveryDir        string
	OperationAuthority *rootedpath.EntryAuthority
	Filesystem         mutationfs.Reader
	Budget             *physicalwork.Budget
}

func (o Options) validate(ctx context.Context) error {
	if ctx == nil || !filepath.IsAbs(o.RecoveryDir) || o.OperationAuthority == nil || o.Filesystem == nil || o.Budget == nil {
		return fmt.Errorf("selected journal requires its recovery root, operation authority, filesystem and budget")
	}
	return ctx.Err()
}

func File(ctx context.Context, journal record.SelectedFile, plans []selectedfile.Plan, options Options) (inventory.ActiveJournal, error) {
	if err := options.validate(ctx); err != nil {
		return inventory.ActiveJournal{}, err
	}
	ordered, err := bindSelectedPlans(journal.Placements(), plans)
	if err != nil {
		return inventory.ActiveJournal{}, err
	}
	estimate, err := selectedwork.ForFile(options.RecoveryDir, journal)
	if err != nil {
		return inventory.ActiveJournal{}, err
	}

	groups := make([][]record.SelectedFileBlob, len(ordered))
	for _, blob := range journal.Blobs() {
		groups[blob.Placement] = append(groups[blob.Placement], blob)
	}
	return options.publish(ctx, journal, estimate, func(open func(string) (io.WriteCloser, error)) error {
		for i, plan := range ordered {
			if err := plan.StageBlobs(ctx, groups[i], open); err != nil {
				return err
			}
		}
		return nil
	})
}

func Skill(ctx context.Context, journal record.Skill, plans []selectedskill.Plan, options Options) (inventory.ActiveJournal, error) {
	if err := options.validate(ctx); err != nil {
		return inventory.ActiveJournal{}, err
	}
	ordered, err := bindSelectedPlans(journal.Placements(), plans)
	if err != nil {
		return inventory.ActiveJournal{}, err
	}
	listed := 0
	for _, plan := range ordered {
		n, err := plan.QualifyRecoveryListingWork(ctx)
		if err != nil {
			return inventory.ActiveJournal{}, err
		}
		if n > math.MaxInt-listed {
			return inventory.ActiveJournal{}, fmt.Errorf("skill recovery listing count overflows")
		}
		listed += n
	}
	estimate, err := selectedwork.ForSkill(options.RecoveryDir, journal, listed)
	if err != nil {
		return inventory.ActiveJournal{}, err
	}

	groups := make([][]record.SkillBlob, len(ordered))
	for _, blob := range journal.Blobs() {
		groups[blob.Placement] = append(groups[blob.Placement], blob)
	}
	return options.publish(ctx, journal, estimate, func(open func(string) (io.WriteCloser, error)) error {
		for i, plan := range ordered {
			if err := plan.StageBlobs(ctx, groups[i], open); err != nil {
				return err
			}
		}
		return nil
	})
}

// Bind each private plan to one complete wire placement, independent of
// caller order. Fingerprint validates the placement and includes its host path.
func bindSelectedPlans[S interface{ Fingerprint() (string, error) }, P interface{ Placement() S }](placements []S, plans []P) ([]P, error) {
	if len(placements) != len(plans) {
		return nil, fmt.Errorf("selected journal requires its complete plan set")
	}
	byPlacement := make(map[string]P, len(plans))
	for _, plan := range plans {
		key, err := plan.Placement().Fingerprint()
		if err != nil {
			return nil, err
		}
		byPlacement[key] = plan
	}
	ordered := make([]P, 0, len(plans))
	for _, placement := range placements {
		key, err := placement.Fingerprint()
		if err != nil {
			return nil, err
		}
		plan, ok := byPlacement[key]
		if !ok {
			return nil, fmt.Errorf("selected plan set differs from journal placements")
		}
		delete(byPlacement, key)
		ordered = append(ordered, plan)
	}
	return ordered, nil
}
