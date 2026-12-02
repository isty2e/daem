package apply

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/operationplan"
	"github.com/isty2e/daem/internal/output"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"

	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/workflow/nativeconfig"
)

var ErrReplacementPlanChanged = errors.New("replacement plan changed; request a fresh dry-run and approval")

type NativeReplacementInput struct {
	WholeDocument bool
	ManifestPath  string
	ID            string
	Keys          []string
}

// NativeReplacementPlan owns one prepared, not-yet-approved direct operation.
// The underlying generic prepared write is deliberately not exposed.
type NativeReplacementPlan struct {
	prepared   *PreparedWrite
	disclosure NativeReplacementDisclosure
}

type NativeReplacementDisclosure struct {
	Contributions []ContributionDiff
	Outputs       []ReplacementOutput
	Fingerprint   string
	Declaration   entity.ID
	Keys          []NativeReplacementKey
	Result        CommandResult
}

type NativeReplacementKey struct {
	Path           output.KeyPath
	File           string
	Action         string
	CurrentPresent bool
	Current        string
	Desired        string
}

func (d NativeReplacementDisclosure) ActionCount() int {
	if len(d.Outputs) == 0 {
		return len(d.Result.Reconciliation.MutatingDecisions())
	}
	count := 0
	for _, o := range d.Outputs {
		if o.Action != "current" {
			count++
		}
	}
	return count
}

func PlanManagedPathReplacement(ctx context.Context, manifest, subject, name string, targets []string) (*NativeReplacementPlan, error) {
	var kind entity.Kind
	switch subject {
	case "instruction":
		kind = entity.KindInstructions
	case "skill":
		kind = entity.KindSkill
	case "hook-asset":
		kind = entity.KindHookAsset
	case "hook":
		kind = entity.KindHook
	case "mcp-server":
		kind = entity.KindMCPServer
	default:
		return nil, commandInputError{cause: fmt.Errorf("unsupported replacement subject %q", subject)}
	}
	id, err := entity.New(kind, name)
	if err != nil {
		return nil, commandInputError{cause: err}
	}
	var selection topologyprojection.ReplacementSelection
	switch kind {
	case entity.KindInstructions, entity.KindHookAsset:
		selection, err = topologyprojection.SelectOwnedFiles(id)
	case entity.KindSkill:
		selection, err = topologyprojection.SelectSkillMembers(id)
	case entity.KindHook:
		selection, err = topologyprojection.SelectHookHandlers(id)
	case entity.KindMCPServer:
		selection, err = topologyprojection.SelectMCPBindings(id)
	default:
		return nil, commandInputError{cause: fmt.Errorf("unsupported replacement kind %q", kind)}
	}
	if err != nil {
		return nil, commandInputError{cause: err}
	}
	return planSelectedReplacement(ctx, manifest, targets, selection)
}

func PlanNativeReplacement(ctx context.Context, input NativeReplacementInput) (*NativeReplacementPlan, error) {
	selection, err := normalizeNativeReplacementInput(input)
	if err != nil {
		return nil, err
	}
	return planSelectedReplacement(ctx, input.ManifestPath, nil, selection)
}

func planSelectedReplacement(ctx context.Context, manifest string, targets []string, selection topologyprojection.ReplacementSelection) (*NativeReplacementPlan, error) {
	prepared, err := PlanWrite(ctx, CommandInput{ManifestPath: manifest, TargetValues: targets, nativeReplacement: selection})
	if err != nil {
		return nil, errors.Join(err, prepared.Close())
	}
	plan := &NativeReplacementPlan{prepared: prepared}
	if prepared.Reconciliation.HasErrors() {
		return nil, errors.Join(fmt.Errorf("replacement is blocked by selected key or ownership constraints"), prepared.Close())
	}
	planned := prepared.lifecycle.planned
	payload, err := replacementApprovalPayload(planned)
	if err != nil {
		return nil, errors.Join(err, prepared.Close())
	}
	digest := sha256.Sum256(payload)
	plan.disclosure = NativeReplacementDisclosure{
		Fingerprint: "v1:" + hex.EncodeToString(digest[:]), Declaration: selection.Declaration(),
		Result: cloneCommandResult(prepared.CommandResult),
	}
	if r := planned.contributionRepair; r != nil {
		plan.disclosure.Outputs = r.outputs
		plan.disclosure.Contributions = r.diff
		return plan, nil
	}
	if planned.skillRepair != nil {
		plan.disclosure.Outputs = planned.skillRepair.outputs
	}
	if _, file := selection.(topologyprojection.FileReplacementSelection); file {
		plan.disclosure.Outputs, err = replacementFileOutputs(planned)
		if err != nil {
			return nil, errors.Join(err, prepared.Close())
		}
	}
	for _, decision := range planned.assessment.Reconciliation.Aggregates() {
		request, err := nativeAuthorityRequestFor(planned, decision.DocumentAddress())
		if err != nil {
			return nil, errors.Join(err, prepared.Close())
		}
		for _, projection := range decision.Projections() {
			before, after := projection.Before(), projection.Expected()
			row := NativeReplacementKey{Path: projection.Contract().Address().KeyPath(), File: request.Path, CurrentPresent: before.Present()}
			nativeSyntax, _ := aggregate.AgentConfigSyntaxForCodec(decision.CodecContractID())
			syntax, err := configdocument.ParseSyntax(nativeSyntax)
			if err != nil {
				return nil, errors.Join(err, prepared.Close())
			}
			if before.Present() {
				row.Current, err = configdocument.DisplayValue(ctx, syntax, before.CanonicalProjection(), nativeconfig.DocumentLimits())
				if err != nil {
					return nil, errors.Join(err, prepared.Close())
				}
			}
			row.Desired, err = configdocument.DisplayValue(ctx, syntax, after.CanonicalProjection(), nativeconfig.DocumentLimits())
			if err != nil {
				return nil, errors.Join(err, prepared.Close())
			}
			switch {
			case len(projection.PreviousStates()) == 0 && !before.Present():
				row.Action = "create"
			case len(projection.PreviousStates()) == 0 && before.CanonicalProjection() == after.CanonicalProjection():
				row.Action = "adopt"
			case len(projection.PreviousStates()) == 0:
				row.Action = "takeover"
			case !before.Present():
				row.Action = "recreate"
			case before.CanonicalProjection() != after.CanonicalProjection():
				row.Action = "replace"
			case projection.Kind() == reconcile.AggregateRecord:
				row.Action = "record"
			default:
				row.Action = "current"
			}
			plan.disclosure.Keys = append(plan.disclosure.Keys, row)
		}
	}
	return plan, nil
}

func (plan *NativeReplacementPlan) Disclosure() NativeReplacementDisclosure {
	result := plan.disclosure
	result.Keys = append([]NativeReplacementKey(nil), result.Keys...)
	result.Outputs = slices.Clone(result.Outputs)
	result.Contributions = slices.Clone(result.Contributions)
	for i := range result.Outputs {
		result.Outputs[i].Consumers = slices.Clone(result.Outputs[i].Consumers)
		result.Outputs[i].Hooks = slices.Clone(result.Outputs[i].Hooks)
		result.Outputs[i].Assets = slices.Clone(result.Outputs[i].Assets)
		result.Outputs[i].Members = slices.Clone(result.Outputs[i].Members)
	}
	result.Result = cloneCommandResult(result.Result)
	return result
}

func (plan *NativeReplacementPlan) Close() error {
	if plan == nil {
		return nil
	}
	return plan.prepared.Close()
}

// ExecuteNativeReplacement consumes consent for the exact semantic plan. The
// ordinary executor reacquires leases, reobserves and compares it before effects.
func ExecuteNativeReplacement(ctx context.Context, plan *NativeReplacementPlan, expected string, options ExecuteOptions) (CommandResult, error) {
	if plan == nil || plan.prepared == nil {
		return CommandResult{}, ErrPreparedWriteUnavailable
	}
	if !strings.HasPrefix(expected, "v1:") || expected != plan.disclosure.Fingerprint {
		return cloneCommandResult(plan.disclosure.Result), ErrReplacementPlanChanged
	}
	options.PlanWasDisclosed = true
	return ExecuteWithOptions(ctx, plan.prepared, options)
}

func nativeReplacementApprovalPayload(planned commandPlan) ([]byte, error) {
	if planned.context.nativeReplacement == nil || len(planned.assessment.NativeSources) != 1 {
		return nil, fmt.Errorf("replacement requires one selected native declaration")
	}
	// The selected document and its claim/route protection enter the
	// fingerprint below. Unrelated carrier state is not replacement intent.
	projected := planned
	projected.assessment.GlobalCarrierClaims = durablecarrier.EmptyGlobalCarrierClaims()
	identity, err := applyOperationIdentity(projected, reconcile.ContextApply)
	if err != nil {
		return nil, err
	}
	observed := planned.assessment.NativeSources[0].SourceContract()
	supply, _ := observed.ExactSupply()
	placement, _ := observed.AgentConfigPlacement()
	selected, err := aggregate.NewDocumentAddress(placement.Target(), placement.Scope(), placement.Destination())
	if err != nil {
		return nil, err
	}
	source := operationplan.ReplacementSource{
		Subject: observed.SubjectID().String(), SourceID: string(supply.SourceID()), ResolvedRef: string(supply.ResolvedRef()),
		ContentHash: string(supply.ContentHash()), Profile: placement.ID(), Grammar: string(placement.Grammar()),
	}
	var protections []operationplan.ReplacementProtection
	for _, evidence := range planned.assessment.NativeApproval {
		if !slices.Contains(evidence.Aliases, selected) {
			continue
		}
		var namespaces []ownershipObservationFingerprintFacts
		for _, alias := range evidence.Aliases {
			fact := ownershipObservationFingerprintFacts{Destination: alias.AggregateRoot().String(), FootprintKind: output.WholePathFootprint().Kind().String()}
			if exact, present := evidence.Authority.Exact(); present {
				fact.AuthorityKind = "exact"
				fact.PathAuthority = pathAuthorityFingerprintFactsFor(exact)
			} else {
				missing, _ := evidence.Authority.Provisional()
				fact.AuthorityKind = "provisional"
				fact.ProvisionalCandidateKey = missing.CandidateKey()
				fact.ProvisionalWitness = missing.CandidateWitness()
				fact.ProvisionalNamespaceKey = missing.Namespace().Key()
				fact.ProvisionalNamespaceWitness = missing.Namespace().Witness()
			}
			namespaces = append(namespaces, fact)
		}
		namespace, err := json.Marshal(namespaces)
		if err != nil {
			return nil, err
		}
		protection := operationplan.ReplacementProtection{Namespace: namespace, Protection: evidence.Protection}
		for _, role := range evidence.Roles {
			child, _ := role.Coordinate().DirectoryChild()
			root := role.RootReference()
			protection.Roles = append(protection.Roles, operationplan.ReplacementRole{
				Root:   operationplan.ReplacementRoot{Identity: root.Identity(), Policy: root.LocatorPolicy()},
				Target: string(role.Target()), Scope: string(role.Scope()), Path: role.Destination().String(), Child: child, Policy: role.PolicyID(),
			})
		}
		for _, root := range evidence.GlobalLocations {
			protection.Global = append(protection.Global, operationplan.ReplacementRoot{Identity: root.Identity(), Policy: root.LocatorPolicy()})
		}
		for _, row := range planned.assessment.CurrentState.ManagedAggregates() {
			contribution := row.Contribution()
			address := contribution.Address()
			if !slices.Contains(evidence.Aliases, address.Document()) {
				continue
			}
			key, _ := address.Footprint().Key()
			protection.Members = append(protection.Members, operationplan.ReplacementMember{
				Subject: row.Subject().String(), Target: string(address.Document().Target()), Scope: string(address.Document().Scope()),
				Path: address.Document().AggregateRoot().String(), Footprint: address.Footprint().Kind().String(), Key: key.String(), Codec: string(contribution.CodecContractID()),
			})
		}
		protections = append(protections, protection)
	}
	limits, err := json.Marshal(nativeconfig.DocumentLimits())
	if err != nil {
		return nil, err
	}
	return operationplan.NativeReplacementPayload(identity, source, protections, limits)
}

func normalizeNativeReplacementInput(input NativeReplacementInput) (topologyprojection.ReplacementSelection, error) {
	id, err := entity.New(entity.KindAgentConfig, input.ID)
	if err != nil {
		return topologyprojection.AgentConfigKeySelection{}, commandInputError{cause: err}
	}
	if input.WholeDocument {
		if len(input.Keys) != 0 {
			return nil, commandInputError{cause: fmt.Errorf("--key and --whole-document are mutually exclusive")}
		}
		return topologyprojection.SelectOwnedFiles(id)
	}
	keys := make([]output.KeyPath, 0, len(input.Keys))
	for _, raw := range input.Keys {
		key, err := output.ParseKeyPath(raw)
		if err != nil {
			return topologyprojection.AgentConfigKeySelection{}, commandInputError{cause: err}
		}
		keys = append(keys, key)
	}
	selection, err := topologyprojection.NewAgentConfigKeySelection(id, keys)
	if err != nil {
		return topologyprojection.AgentConfigKeySelection{}, commandInputError{cause: err}
	}
	return selection, nil
}
