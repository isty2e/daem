package authoring

import (
	"context"
	"testing"
	"time"

	"github.com/isty2e/daem/internal/assurance/durable"
	journalpublication "github.com/isty2e/daem/internal/effect/journal/publication"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/statefile"

	journal "github.com/isty2e/daem/internal/effect/journal/recoveryoperation"
	"github.com/isty2e/daem/internal/effect/journal/retirement"

	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/output"

	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/target"
)

func captureUnmanageActiveJournal(
	t *testing.T,
	paths daempaths.Paths,
) (journalpublication.CaptureResult, retirement.Identity) {
	t.Helper()
	operationID := journalpublication.OperationID(
		time.Date(2026, time.July, 31, 12, 0, 0, 0, time.UTC),
	)
	fixture := newUnmanageTestFixture(
		t,
		"context7",
		"context7@official",
		target.ScopeProject,
	)
	after, err := durable.NewSnapshot(durable.SnapshotInput{
		ManagedCarrierClaims: []durablecarrier.ManagedCarrierClaim{
			unmanageTestClaim(t, fixture, unmanageTestOwner(t, paths)),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := journalpublication.CaptureJournalWithOptions(
		t.Context(),
		unmanageJournalPaths(paths),
		operationID,
		time.Date(2026, time.July, 31, 12, 0, 0, 0, time.UTC),
		durable.EmptySnapshot(),
		after,
		journalpublication.CaptureOptions{
			Resolver: func(output.Destination) (string, error) {
				return "", nil
			},
			StateCodec: statefile.Codec{},
			Filesystem: storagecommit.Adapter{},
		},
	)
	if err != nil {
		t.Fatalf("CaptureJournalWithOptions: %v", err)
	}
	recoverable, err := journal.LoadRecoverablePlanWithOptions(
		t.Context(),
		unmanageJournalPaths(paths),
		journal.PlanLoadOptions{
			StateCodec: statefile.Codec{},
			StateReader: func(context.Context) (durable.Snapshot, error) {
				return durable.EmptySnapshot(), nil
			},
			Filesystem: storagecommit.Adapter{},
		},
	)
	if err != nil {
		t.Fatalf("LoadRecoverablePlanWithOptions: %v", err)
	}
	active, ok := journal.ActiveRecoveryPlan(recoverable)
	if !ok {
		t.Fatal("captured journal did not produce an active recovery plan")
	}
	fingerprint, err := active.JournalAuthorityFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	identity, err := retirement.NewIdentity(operationID, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	return result, identity
}

func unmanageJournalPaths(paths daempaths.Paths) journalpublication.Paths {
	return journalpublication.Paths{
		RecoveryDir:   paths.RecoveryDir,
		StatefilePath: paths.StatefilePath,
		ManifestRoot:  paths.ManifestRoot,
		DataDir:       paths.DataDir,
	}
}
