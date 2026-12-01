package physicalhostpath

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	codexhostpath "github.com/isty2e/daem/internal/output/hostpath/codex"
)

// CodexHomeUnavailable is a local selection failure. Cancellation and exhaustion
// of the caller's traversal budget remain failures of the enclosing operation.
type CodexHomeUnavailable struct{ cause error }

func (failure CodexHomeUnavailable) Error() string { return failure.cause.Error() }
func (failure CodexHomeUnavailable) Unwrap() error { return failure.cause }

type homePathBudget struct {
	rootedpath.PhysicalTraversalBudget
	refused bool
}

func (budget *homePathBudget) AdmitPathComponents(count int) error {
	err := budget.PhysicalTraversalBudget.AdmitPathComponents(count)
	budget.refused = budget.refused || err != nil
	return err
}

// CodexHome identifies one namespace, including a prospective output directory.
type CodexHome struct {
	reference pathauthority.Reference
	exists    bool
}

func (home CodexHome) Reference() pathauthority.Reference { return home.reference }
func (home CodexHome) Exists() bool                       { return home.exists }

func ObserveCodexHostHome(ctx context.Context, selected codexhostpath.Home, budget rootedpath.PhysicalTraversalBudget) (CodexHome, error) {
	return observeHomeAt(ctx, selected, !selected.Configured(), budget)
}

// ObserveCodexOutputHome permits creating ordinary files under a prospective
// configured directory; this does not qualify a delegated Codex invocation.
func ObserveCodexOutputHome(ctx context.Context, selected codexhostpath.Home, budget rootedpath.PhysicalTraversalBudget) (CodexHome, error) {
	return observeHomeAt(ctx, selected, true, budget)
}

func observeHomeAt(ctx context.Context, selected codexhostpath.Home, allowMissing bool, budget rootedpath.PhysicalTraversalBudget) (CodexHome, error) {
	if ctx == nil || selected.Locator() == "" {
		return CodexHome{}, fmt.Errorf("Codex home observation requires context and a selected location")
	}
	if err := ctx.Err(); err != nil {
		return CodexHome{}, err
	}
	if budget == nil {
		return CodexHome{}, fmt.Errorf("Codex home observation requires a path budget")
	}
	admission := homePathBudget{PhysicalTraversalBudget: budget}
	pathFailure := func(err error) error {
		if admission.refused {
			return err
		}
		return CodexHomeUnavailable{cause: err}
	}

	const depth = physicalwork.MaximumPhysicalPathDepth
	resolved, err := rootedpath.ResolveRootSelectorBounded(selected.Locator(), depth, &admission)
	if err != nil {
		return CodexHome{}, pathFailure(fmt.Errorf("resolve %s Codex home: %w", selected.Source(), err))
	}
	observed, err := mutation.ObserveDirectoryEntryAuthorityBounded(resolved, depth, &admission)
	if err != nil {
		return CodexHome{}, pathFailure(fmt.Errorf("observe Codex home namespace %q: %w", resolved, err))
	}
	home, exact := observed.Reference()
	if !exact {
		if _, provisional := observed.Provisional(); allowMissing && provisional {
			return CodexHome{}, CodexHomeUnavailable{cause: fmt.Errorf("Codex home %q is not yet qualified; create the directory and retry", resolved)}
		}
		return CodexHome{}, CodexHomeUnavailable{cause: fmt.Errorf("Codex home %q has no exact namespace", resolved)}
	}

	info, err := os.Lstat(home.Locator())
	switch {
	case err == nil:
		if !info.IsDir() {
			return CodexHome{}, CodexHomeUnavailable{cause: fmt.Errorf("%s Codex home %q is not a directory", selected.Source(), home.Locator())}
		}
		return CodexHome{reference: home, exists: true}, ctx.Err()
	case allowMissing && errors.Is(err, os.ErrNotExist):
		return CodexHome{reference: home}, ctx.Err()
	default:
		return CodexHome{}, CodexHomeUnavailable{cause: fmt.Errorf("inspect %s Codex home: %w", selected.Source(), err)}
	}
}
