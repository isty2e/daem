package apply

import (
	"context"
	"errors"
	"fmt"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	assurancehostroute "github.com/isty2e/daem/internal/assurance/hostroute"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	executeconfigrelation "github.com/isty2e/daem/internal/effect/execute/configrelation"
	"github.com/isty2e/daem/internal/effect/mutation"
	"github.com/isty2e/daem/internal/reconcile/carrierabsence"
	"github.com/isty2e/daem/internal/target"
)

type relationAuthorityPathFact struct {
	path   string
	target target.Target
	scope  target.Scope
	access mutation.AccessMode
}

type carrierRemovalPostconditionError struct {
	reason assurancehostroute.ResultReasonCode
}

func (err carrierRemovalPostconditionError) Error() string {
	return fmt.Sprintf("pending carrier removal did not converge: %s", err.reason)
}

func relationAuthorityPathFacts(
	actions []carrierabsence.Action,
	paths []observerelation.AuthorityPath,
) []relationAuthorityPathFact {
	type targetScope struct {
		target target.Target
		scope  target.Scope
	}
	exclusive := make(map[targetScope]struct{})
	for _, action := range actions {
		if action.MutatesDirectProjection() {
			exclusive[targetScope{target: action.Target(), scope: action.Scope()}] = struct{}{}
		}
	}
	result := make([]relationAuthorityPathFact, 0, len(paths))
	for _, path := range paths {
		access := mutation.AccessShared
		if _, present := exclusive[targetScope{
			target: path.Target(),
			scope:  path.Scope(),
		}]; present {
			access = mutation.AccessExclusive
		}
		result = append(result, relationAuthorityPathFact{
			path: path.Path(), target: path.Target(), scope: path.Scope(), access: access,
		})
	}
	return result
}

func runDirectProjectionRemoval(
	ctx context.Context,
	input carrierRemovalInput,
	action carrierabsence.Action,
	result *carrierRemovalResult,
) (resultErr error) {
	removal, err := executeconfigrelation.NewRemovalPlan(executeconfigrelation.RemovalInput{
		Target:         action.Target(),
		Scope:          action.Scope(),
		Carrier:        action.Claim().Identity().Carrier().Family(),
		Source:         string(action.Claim().Identity().ExpectedRelation().SubjectKey()),
		AuthorityPaths: input.RelationAuthorityPaths,
	})
	if err != nil {
		return err
	}
	physicalAuthority, err := removal.PhysicalAuthority()
	if err != nil {
		return err
	}
	bound, err := removal.Bind(input.ProjectRoot, input.SelectedRoot)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, input.closeBoundRemoval(bound)) }()

	if err := prepareRemovalEffects(ctx, input, physicalAuthority); err != nil {
		return err
	}
	pending, err := commitPendingRemoval(ctx, input, action, result, durablecarrier.EffectBaselineSet{}, nil)
	if err != nil {
		return err
	}
	if err := input.StatefileAuthority.Validate(ctx); err != nil {
		return fmt.Errorf("validate StateDir before direct carrier removal: %w", err)
	}
	if _, err := bound.Execute(ctx, filesystem(input)); err != nil {
		return fmt.Errorf("execute direct config relation removal: %w", err)
	}
	if err := input.StatefileAuthority.Validate(ctx); err != nil {
		return err
	}
	if err := validateRetainedRemovalBoundary(ctx, input); err != nil {
		return err
	}
	if err := verifyCurrentRemovalPostconditions(ctx, input, action, pending, result); err != nil {
		return err
	}
	return retireClaim(ctx, input, action, pending, result)
}

func verifyCurrentRemovalPostconditions(
	ctx context.Context,
	input carrierRemovalInput,
	action carrierabsence.Action,
	pending durablecarrier.PendingCarrierRemoval,
	result *carrierRemovalResult,
) error {
	if input.Observer == nil {
		return fmt.Errorf("current carrier removal observer is required")
	}
	observation := input.Observer(
		ctx,
		pending,
		append(
			result.State.ManagedCarrierClaims(),
			result.GlobalClaims.Claims()...,
		),
	)
	verification, err := assurancehostroute.VerifyCurrentPostconditions(
		assurancehostroute.CurrentVerificationInput{
			Subject:      action.Subject(),
			RouteRequest: pending.RemoveRequest(),
			Observation:  observation,
			RequiredPostcondition: assurancehostroute.RequirePostconditions(
				assurancehostroute.RelationPostconditionAbsent,
				pending.EffectPostconditions(),
			),
		},
	)
	if err != nil {
		return err
	}
	if !verification.Satisfied() {
		return carrierRemovalPostconditionError{reason: verification.Reason()}
	}
	return nil
}
