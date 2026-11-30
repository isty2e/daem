package apply

import (
	"encoding/json"
	"fmt"
	"sort"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/observe"
	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/operationplan"
	realizationdelegate "github.com/isty2e/daem/internal/realization/delegate"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/carrieradoption"
	"github.com/isty2e/daem/internal/topology"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

type mcpProviderFingerprintFacts struct {
	Contribution  topology.SubjectID
	Carrier       topology.SubjectID
	Relation      topology.SubjectID
	Consumers     []topology.SubjectID
	State         string
	Reason        string
	Version       string
	MappedCodec   string
	RequiredCodec string
	FailureDetail string
}

type pathAuthorityFingerprintFacts struct {
	Key              string
	SemanticsWitness string
}

type ownershipOwnerFingerprintFacts struct {
	StatefileAuthority pathAuthorityFingerprintFacts
	ManifestPath       string
}

type ownershipObservationFingerprintFacts struct {
	Destination                 string
	FootprintKind               string
	KeyPath                     string
	AuthorityKind               string
	PathAuthority               pathAuthorityFingerprintFacts
	ProvisionalCandidateKey     string
	ProvisionalWitness          string
	ProvisionalNamespaceKey     string
	ProvisionalNamespaceWitness string
	ClaimPresent                bool
	ClaimStatefileAuthority     pathAuthorityFingerprintFacts
	ClaimManifestPath           string
	ClaimState                  string
	ClaimOperationID            string
}

type carrierClaimFingerprintFacts struct {
	CodexHome          pathAuthorityFingerprintFacts `json:",omitzero"`
	StatefileAuthority pathAuthorityFingerprintFacts
	ManifestPath       string
	CarrierSubject     topology.SubjectID
	RelationSubject    topology.SubjectID
	RelationSubjectKey string
	ManagedInstanceKey string
	InstallRequest     realizationdelegate.Request
	Provenance         durablecarrier.ClaimProvenance
	PendingPin         *carrierPinFingerprintFacts
}

type relationFingerprintFacts struct {
	CodexHome            pathAuthorityFingerprintFacts
	RecordedCodexHome    pathAuthorityFingerprintFacts `json:",omitzero"`
	PinChange            *relationPinFingerprintFacts
	Basis                reconcile.RelationActionBasis
	Kind                 reconcile.RelationActionKind
	Subject              topology.SubjectID
	Target               string
	Scope                string
	SourceNamespace      string
	RelationSubjectKey   string
	RouteRequest         realizationdelegate.Request
	CorrelationState     observerelation.CorrelationState
	CorrelationReason    observerelation.ReasonCode
	EvidenceAvailability observerelation.InventoryAvailability
	EvidenceFreshness    observerelation.EvidenceFreshness
	Watchpoints          []observerelation.Watchpoint
	Reason               reconcile.RelationReasonCode
	Execution            reconcile.RelationExecutionClass
	AdmissionRow         reconcile.RelationRouteAdmissionRow
	RequestedOutcome     reconcile.RelationAdmissionOutcome
	SelectedOutcome      reconcile.RelationAdmissionOutcome
	ObservationPolicy    reconcile.RelationObservationPolicy
}

type relationOrderFingerprintFacts struct {
	Target                string
	Scope                 string
	ClassID               string
	SequenceID            string
	RuntimeMeaning        string
	ConstraintFingerprint string
	Authority             string
	Revision              string
	Kind                  reconcile.RelationOrderDecisionKind
	Reason                reconcile.RelationOrderReason
	Detail                string
	DesiredMembers        []relationOrderMemberFingerprintFacts
	ObservedMembers       []relationOrderMemberFingerprintFacts
	MissingMembers        []relationOrderMemberFingerprintFacts
	ForeignRows           int
	PrecedenceChanges     []relationOrderPrecedenceFingerprintFacts
}

type relationOrderMemberFingerprintFacts struct {
	Subject          topology.SubjectID
	HostLoadIdentity string
}

type relationOrderPrecedenceFingerprintFacts struct {
	ManagedSubject      topology.SubjectID
	ForeignIdentity     string
	ManagedWasBefore    bool
	ManagedWillBeBefore bool
}

type carrierAdoptionFingerprintFacts struct {
	Subject      topology.SubjectID
	Target       string
	Scope        string
	Result       carrieradoption.Result
	Blocker      carrieradoption.LifecycleBlocker
	PlanIdentity carrieradoption.PlanIdentity
}

func carrierAdoptionFingerprintRows(actions []carrieradoption.Action) []carrierAdoptionFingerprintFacts {
	facts := make([]carrierAdoptionFingerprintFacts, 0, len(actions))
	for _, action := range actions {
		facts = append(facts, carrierAdoptionFingerprintFacts{
			Subject: action.Subject(), Target: string(action.Target()), Scope: string(action.Scope()),
			Result: action.Result(), Blocker: action.Lifecycle().Blocker(), PlanIdentity: action.PlanIdentity(),
		})
	}
	return facts
}

type delegateFingerprintFacts struct {
	Subject      topology.SubjectID
	Target       string
	Scope        string
	Plan         delegatePlanFingerprintFacts
	Status       reconcile.DelegateDisposition
	Outcome      reconcile.DelegatePolicyOutcome
	Risks        []reconcile.DelegateRisk
	Dependencies []reconcile.DelegateDependency
}

type delegatePlanFingerprintFacts struct {
	IdentityKey string
	RunnerKind  realizationdelegate.RunnerKind
	Command     string
	Args        []string
	Env         []delegateEnvFingerprintFacts
	Packages    []delegatePackageFingerprintFacts
	PinPolicy   realizationdelegate.PinPolicy
}

type delegateEnvFingerprintFacts struct {
	Name       string
	SourceName string
}

type delegatePackageFingerprintFacts struct {
	Ecosystem realizationdelegate.PackageEcosystem
	Name      string
	Selector  string
}

type diagnosticFingerprintFacts struct {
	Severity      findings.Severity
	Code          string
	EntityKind    string
	EntityName    string
	Target        string
	Scope         string
	Event         string
	Command       string
	Detail        string
	Repairability string
	RepairActions []string
	ManualReasons []string
	NextStep      string
}

func applyOperationIdentity(
	planned commandPlan,
	operationContext reconcile.OperationContext,
) (operationplan.ApplyIdentityInput, error) {
	projectRoot, err := projectRootFingerprint(planned)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	result := planned.result
	relations := relationFingerprintRows(planned.assessment.Reconciliation.Relations())
	relationOrders := relationOrderFingerprintRows(
		planned.assessment.Reconciliation.RelationOrders(),
	)
	carrierAbsences := carrierAbsenceFingerprintRows(
		planned.assessment.Reconciliation.CarrierAbsences(),
	)
	carrierAdoptions := carrierAdoptionFingerprintRows(planned.assessment.Reconciliation.CarrierAdoptions())

	delegates := delegateFingerprintRows(result.Reconciliation.Delegates())

	targets := planned.context.Selection.Targets()
	targetValues := make([]string, 0, len(targets))
	for _, selected := range targets {
		targetValues = append(targetValues, string(selected))
	}
	owner := ownershipOwnerFingerprintFacts{
		StatefileAuthority: pathAuthorityFingerprintFactsFor(
			planned.assessment.Owner.StatefileAuthority(),
		),
		ManifestPath: planned.assessment.Owner.ManifestPath(),
	}
	managedPaths, err := marshalApplyFingerprintProjection(
		managedPathFingerprintRows(planned.assessment.Reconciliation.ManagedPaths()),
	)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	aggregates, err := marshalApplyFingerprintProjection(
		aggregateFingerprintRows(planned.assessment.Reconciliation.Aggregates()),
	)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	mcpProviders, err := marshalApplyFingerprintProjection(
		mcpProviderFingerprintRows(planned.assessment.MCPProviders),
	)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	relationActions, err := marshalApplyFingerprintProjection(relations)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	relationOrdersJSON, err := marshalApplyFingerprintProjection(relationOrders)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	carrierAdoptionsJSON, err := marshalApplyFingerprintProjection(carrierAdoptions)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	carrierAbsencesJSON, err := marshalApplyFingerprintProjection(carrierAbsences)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	delegateActions, err := marshalApplyFingerprintProjection(delegates)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	ownerJSON, err := marshalApplyFingerprintProjection(owner)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	ownership, err := marshalApplyFingerprintProjection(
		ownershipFingerprintFacts(planned.assessment.Ownership),
	)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	carrierClaims, err := marshalApplyFingerprintProjection(
		carrierClaimFingerprintRows(planned.assessment.GlobalCarrierClaims),
	)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	diagnostics, err := marshalApplyFingerprintProjection(diagnosticFingerprintRows(result.Diagnostics))
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	projectRootJSON, err := marshalApplyFingerprintProjection(projectRoot)
	if err != nil {
		return operationplan.ApplyIdentityInput{}, err
	}
	var handoffsJSON json.RawMessage
	if expectation, present := planned.assessment.Reconciliation.CarrierHandoff(); present {
		after := expectation.After()
		handoffsJSON, err = marshalApplyFingerprintProjection(struct {
			Relations []relationFingerprintFacts
			Orders    []relationOrderFingerprintFacts
			Absences  []carrierAbsenceFingerprintFacts
			Providers []mcpProviderFingerprintFacts
			Adoptions []carrierAdoptionFingerprintFacts
		}{
			relationFingerprintRows(after.Relations()), relationOrderFingerprintRows(after.RelationOrders()),
			carrierAbsenceFingerprintRows(expectation.Handoffs().Retirements()), mcpProviderFingerprintRows(planned.assessment.ReservationMCPProviders()),
			carrierAdoptionFingerprintRows(after.CarrierAdoptions()),
		})
		if err != nil {
			return operationplan.ApplyIdentityInput{}, err
		}
	}
	return operationplan.ApplyIdentityInput{
		ManifestPath:        result.ManifestPath,
		LockfilePath:        result.LockfilePath,
		LockfileExplicit:    result.LockfileExplicit,
		Targets:             targetValues,
		ManageUnmanaged:     planned.context.ManageUnmanagedMatches,
		DelegateMode:        string(operationContext),
		ManagedPaths:        managedPaths,
		Aggregates:          aggregates,
		MCPProviders:        mcpProviders,
		RelationActions:     relationActions,
		RelationOrders:      relationOrdersJSON,
		CarrierAdoptions:    carrierAdoptionsJSON,
		CarrierAbsences:     carrierAbsencesJSON,
		CarrierHandoffs:     handoffsJSON,
		DelegateActions:     delegateActions,
		Owner:               ownerJSON,
		Ownership:           ownership,
		GlobalCarrierClaims: carrierClaims,
		Diagnostics:         diagnostics,
		ProjectRoot:         projectRootJSON,
	}, nil
}

func marshalApplyFingerprintProjection[T any](value T) (json.RawMessage, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("fingerprint apply plan: %w", err)
	}
	return json.RawMessage(payload), nil
}

func pathAuthorityFingerprintFactsFor(
	authority pathauthority.Exact,
) pathAuthorityFingerprintFacts {
	return pathAuthorityFingerprintFacts{
		Key:              authority.Key(),
		SemanticsWitness: authority.Witness(),
	}
}

func relationOrderFingerprintRows(
	decisions []reconcile.RelationOrderDecision,
) []relationOrderFingerprintFacts {
	rows := make([]relationOrderFingerprintFacts, 0, len(decisions))
	for _, decision := range decisions {
		rows = append(rows, relationOrderFingerprintFacts{
			Target:                string(decision.Target()),
			Scope:                 string(decision.Scope()),
			ClassID:               string(decision.ClassID()),
			SequenceID:            string(decision.SequenceID()),
			RuntimeMeaning:        string(decision.RuntimeMeaning()),
			ConstraintFingerprint: decision.ConstraintFingerprint(),
			Authority:             string(decision.Authority()),
			Revision:              string(decision.Revision()),
			Kind:                  decision.Kind(),
			Reason:                decision.Reason(),
			Detail:                decision.Detail(),
			DesiredMembers:        relationOrderMemberFingerprintRows(decision.DesiredMembers()),
			ObservedMembers:       relationOrderMemberFingerprintRows(decision.ObservedMembers()),
			MissingMembers:        relationOrderMemberFingerprintRows(decision.MissingMembers()),
			ForeignRows:           decision.ForeignRowCount(),
			PrecedenceChanges: relationOrderPrecedenceFingerprintRows(
				decision.PrecedenceChanges(),
			),
		})
	}
	return rows
}

func relationOrderMemberFingerprintRows(
	members []hostrelation.RelationOrderMember,
) []relationOrderMemberFingerprintFacts {
	rows := make([]relationOrderMemberFingerprintFacts, 0, len(members))
	for _, member := range members {
		rows = append(rows, relationOrderMemberFingerprintFacts{
			Subject:          member.Subject(),
			HostLoadIdentity: string(member.HostLoadIdentity()),
		})
	}
	return rows
}

func relationOrderPrecedenceFingerprintRows(
	changes []observerelation.PrecedenceChange,
) []relationOrderPrecedenceFingerprintFacts {
	rows := make([]relationOrderPrecedenceFingerprintFacts, 0, len(changes))
	for _, change := range changes {
		rows = append(rows, relationOrderPrecedenceFingerprintFacts{
			ManagedSubject:      change.ManagedSubject(),
			ForeignIdentity:     string(change.ForeignIdentity()),
			ManagedWasBefore:    change.ManagedWasBefore(),
			ManagedWillBeBefore: change.ManagedWillBeBefore(),
		})
	}
	return rows
}

func relationFingerprintRows(
	actions []reconcile.RelationAction,
) []relationFingerprintFacts {
	relations := make([]relationFingerprintFacts, 0, len(actions))
	for _, action := range actions {
		relations = append(relations, relationFingerprintRow(action))
	}
	return relations
}

func relationFingerprintRow(action reconcile.RelationAction) relationFingerprintFacts {
	admission := action.RouteAdmission()
	return relationFingerprintFacts{
		PinChange:            relationPinFingerprint(action),
		CodexHome:            pathAuthorityFingerprintFactsFor(action.CodexHome().Identity()),
		RecordedCodexHome:    pathAuthorityFingerprintFactsFor(action.RecordedCodexHome().Identity()),
		Basis:                action.Basis(),
		Kind:                 action.Kind(),
		Subject:              action.Subject(),
		Target:               string(action.Target()),
		Scope:                string(action.Scope()),
		SourceNamespace:      action.SourceNamespace(),
		RelationSubjectKey:   action.RelationSubjectKey(),
		RouteRequest:         action.RouteRequest(),
		CorrelationState:     action.CorrelationState(),
		CorrelationReason:    action.CorrelationReason(),
		EvidenceAvailability: action.EvidenceAvailability(),
		EvidenceFreshness:    action.EvidenceFreshness(),
		Watchpoints:          action.Watchpoints(),
		Reason:               action.Reason(),
		Execution:            action.Execution(),
		AdmissionRow:         admission.Row(),
		RequestedOutcome:     admission.RequestedOutcome(),
		SelectedOutcome:      admission.SelectedOutcome(),
		ObservationPolicy:    admission.ObservationPolicy(),
	}
}

func mcpProviderFingerprintRows(
	prerequisites []readiness.MCPProviderPrerequisite,
) []mcpProviderFingerprintFacts {
	rows := make([]mcpProviderFingerprintFacts, 0, len(prerequisites))
	for _, prerequisite := range prerequisites {
		observation := prerequisite.Observation()
		rows = append(rows, mcpProviderFingerprintFacts{
			Contribution:  observation.Contribution().SubjectID(),
			Carrier:       observation.Carrier().CarrierSubject(),
			Relation:      observation.Carrier().RelationSubject(),
			Consumers:     observation.Consumers(),
			State:         string(prerequisite.State()),
			Reason:        string(prerequisite.Reason()),
			Version:       observation.Version(),
			MappedCodec:   string(observation.MappedCodec()),
			RequiredCodec: string(prerequisite.RequiredCodec()),
			FailureDetail: prerequisite.Detail(),
		})
	}
	sort.Slice(rows, func(left int, right int) bool {
		return topology.CompareSubjectID(rows[left].Contribution, rows[right].Contribution) < 0
	})
	return rows
}

func diagnosticFingerprintRows(values []findings.Diagnostic) []diagnosticFingerprintFacts {
	rows := make([]diagnosticFingerprintFacts, 0, len(values))
	for _, diagnostic := range values {
		rows = append(rows, diagnosticFingerprintFacts{
			Severity:      diagnostic.Severity,
			Code:          diagnostic.Code,
			EntityKind:    string(diagnostic.EntityID.Kind()),
			EntityName:    diagnostic.EntityID.Name(),
			Target:        string(diagnostic.Target),
			Scope:         string(diagnostic.Scope),
			Event:         diagnostic.Event,
			Command:       diagnostic.Command,
			Detail:        diagnostic.Detail,
			Repairability: diagnostic.Repairability,
			RepairActions: append([]string(nil), diagnostic.RepairActions...),
			ManualReasons: append([]string(nil), diagnostic.ManualReasons...),
			NextStep:      diagnostic.NextStep,
		})
	}
	sort.Slice(rows, func(left int, right int) bool {
		leftBytes, _ := json.Marshal(rows[left])
		rightBytes, _ := json.Marshal(rows[right])
		return string(leftBytes) < string(rightBytes)
	})
	return rows
}

func delegatePlanFingerprint(plan realizationdelegate.DelegatePlan) delegatePlanFingerprintFacts {
	command := plan.Command()
	envBindings := plan.Env().Bindings()
	env := make([]delegateEnvFingerprintFacts, 0, len(envBindings))
	for _, binding := range envBindings {
		env = append(env, delegateEnvFingerprintFacts{
			Name:       binding.Name(),
			SourceName: binding.SourceName(),
		})
	}
	facts := delegatePlanFingerprintFacts{
		IdentityKey: plan.IdentityKey(),
		RunnerKind:  plan.Runner().Kind(),
		Command:     command.Executable(),
		Args:        command.Args(),
		Env:         env,
		PinPolicy:   plan.PinPolicy(),
	}
	for _, packageRef := range plan.PackageRefs() {
		facts.Packages = append(facts.Packages, delegatePackageFingerprintFacts{
			Ecosystem: packageRef.Ecosystem(),
			Name:      packageRef.Name(),
			Selector:  packageRef.Selector(),
		})
	}
	return facts
}

func carrierClaimFingerprintRows(
	registry durablecarrier.GlobalCarrierClaims,
) []carrierClaimFingerprintFacts {
	claims := registry.Claims()
	rows := make([]carrierClaimFingerprintFacts, 0, len(claims))
	for _, claim := range claims {
		rows = append(rows, carrierClaimFingerprintFact(claim))
	}
	return rows
}

func carrierClaimFingerprintFact(
	claim durablecarrier.ManagedCarrierClaim,
) carrierClaimFingerprintFacts {
	identity := claim.Identity()
	relation := identity.ExpectedRelation()
	return carrierClaimFingerprintFacts{
		StatefileAuthority: pathAuthorityFingerprintFactsFor(claim.Owner().StatefileAuthority()),
		CodexHome:          pathAuthorityFingerprintFactsFor(claim.CodexHome().Identity()),
		ManifestPath:       claim.Owner().ManifestPath(),
		CarrierSubject:     identity.CarrierSubject(),
		RelationSubject:    identity.RelationSubject(),
		RelationSubjectKey: string(relation.SubjectKey()),
		ManagedInstanceKey: string(relation.ManagedInstanceKey()),
		InstallRequest:     claim.InstallRequest(),
		Provenance:         claim.Provenance(),
		PendingPin:         carrierPinFingerprint(claim),
	}
}

func ownershipFingerprintFacts(
	observations []observe.OwnershipObservation,
) []ownershipObservationFingerprintFacts {
	facts := make([]ownershipObservationFingerprintFacts, 0, len(observations))
	for _, observation := range observations {
		footprint := observation.Footprint()
		key, _ := footprint.Key()
		fact := ownershipObservationFingerprintFacts{
			Destination:   observation.Destination().String(),
			FootprintKind: footprint.Kind().String(),
			KeyPath:       key.String(),
		}
		if address, exact := observation.ExactAddress(); exact {
			fact.AuthorityKind = "exact"
			fact.PathAuthority = pathAuthorityFingerprintFactsFor(address.PathAuthority())
		} else if provisional, present := observation.ProvisionalPath(); present {
			namespace := provisional.Namespace()
			fact.AuthorityKind = "provisional"
			fact.ProvisionalCandidateKey = provisional.CandidateKey()
			fact.ProvisionalWitness = provisional.CandidateWitness()
			fact.ProvisionalNamespaceKey = namespace.Key()
			fact.ProvisionalNamespaceWitness = namespace.Witness()
		}
		if claim, present := observation.Claim().Get(); present {
			fact.ClaimPresent = true
			fact.ClaimStatefileAuthority = pathAuthorityFingerprintFactsFor(
				claim.Owner().StatefileAuthority(),
			)
			fact.ClaimManifestPath = claim.Owner().ManifestPath()
			fact.ClaimState = string(claim.State())
			fact.ClaimOperationID = claim.OperationID()
		}
		facts = append(facts, fact)
	}
	sort.Slice(facts, func(left int, right int) bool {
		leftKey := ownershipAuthorityFingerprintKey(facts[left])
		rightKey := ownershipAuthorityFingerprintKey(facts[right])
		if leftKey != rightKey {
			return leftKey < rightKey
		}
		if facts[left].FootprintKind != facts[right].FootprintKind {
			return facts[left].FootprintKind < facts[right].FootprintKind
		}
		if facts[left].KeyPath != facts[right].KeyPath {
			return facts[left].KeyPath < facts[right].KeyPath
		}
		return facts[left].Destination < facts[right].Destination
	})
	return facts
}

func ownershipAuthorityFingerprintKey(facts ownershipObservationFingerprintFacts) string {
	if facts.AuthorityKind == "exact" {
		return "exact\x00" + facts.PathAuthority.Key + "\x00" + facts.PathAuthority.SemanticsWitness
	}
	return "provisional\x00" + facts.ProvisionalCandidateKey + "\x00" + facts.ProvisionalWitness +
		"\x00" + facts.ProvisionalNamespaceKey + "\x00" + facts.ProvisionalNamespaceWitness
}
