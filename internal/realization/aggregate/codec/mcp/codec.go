package mcpcodec

import (
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	topologymcp "github.com/isty2e/daem/internal/topology/mcp"
)

type mcpProjectionCodec struct {
	contractID aggregate.CodecContractID
}

const maximumDocumentBytes int64 = 4 << 20

type mcpSelectedProjection struct {
	contract    aggregate.ProjectionContract
	serverID    string
	contentPath aggregate.ContentPath
}

// For returns the MCP codec implementing contractID.
func For(contractID aggregate.CodecContractID) (aggregate.Codec, bool) {
	if !MCPCodecContractImplemented(contractID) {
		return nil, false
	}
	return mcpProjectionCodec{contractID: contractID}, true
}

// ValidateContributions rejects a forged or non-renderable MCP projection.
func (codec mcpProjectionCodec) ValidateContributions(contributions aggregate.ContributionSet) error {
	items := contributions.Contributions()
	if len(items) != 1 {
		return fmt.Errorf("MCP contribution set requires exactly one subject")
	}
	contribution := items[0].Contribution()
	if err := contribution.Validate(); err != nil {
		return err
	}
	if contribution.CodecContractID() != codec.ContractID() {
		return fmt.Errorf(
			"MCP contribution codec contract %q does not match codec %q",
			contribution.CodecContractID(),
			codec.ContractID(),
		)
	}
	operations, ok := ImplementedMCPPlacementOperationsForContract(
		aggregate.MCPPlacementID(contribution.Address().PlacementID()),
		contribution.CodecContractID(),
	)
	if !ok {
		return fmt.Errorf(
			"MCP contribution placement %q is not implemented",
			contribution.Address().PlacementID(),
		)
	}
	if operations.Placement().CodecContractID() != contribution.CodecContractID() {
		return fmt.Errorf(
			"MCP contribution placement %q does not implement codec contract %q",
			contribution.Address().PlacementID(),
			contribution.CodecContractID(),
		)
	}
	contentPath, err := contribution.Address().LegacyContentPath()
	if err != nil {
		return fmt.Errorf("MCP contribution legacy scope: %w", err)
	}
	serverID, ok := operations.ServerIDFromContentPath(contentPath)
	if !ok {
		return fmt.Errorf("MCP contribution content path %q is outside its placement", contentPath)
	}
	id, err := entity.New(entity.KindMCPServer, serverID)
	if err != nil {
		return fmt.Errorf("MCP contribution server identity: %w", err)
	}
	subject, err := topologymcp.ProjectionSubject(contribution.Target(), contribution.Scope(), id.Name())
	if err != nil {
		return err
	}
	item, err := aggregate.NewSubjectContribution(subject, contribution)
	if err != nil {
		return err
	}
	desired, err := aggregate.NewContributionSet([]aggregate.SubjectContribution{item})
	if err != nil {
		return err
	}
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{contribution.Contract()})
	if err != nil {
		return err
	}
	beforeState, err := aggregate.NewProjectionState(contribution.Contract(), false, false, "")
	if err != nil {
		return err
	}
	before, err := aggregate.NewSnapshot(false, selection, []aggregate.ProjectionState{beforeState})
	if err != nil {
		return err
	}
	intent, err := aggregate.NewProjectionIntent(beforeState, &desired)
	if err != nil {
		return err
	}
	codecPlan, err := aggregate.NewPlan(before, []aggregate.ProjectionIntent{intent})
	if err != nil {
		return err
	}
	if _, failure := codec.Render(aggregate.AbsentDocument(), codecPlan); failure != nil {
		return failure
	}
	return nil
}

func (codec mcpProjectionCodec) ContractID() aggregate.CodecContractID {
	return codec.contractID
}

func (codec mcpProjectionCodec) CanonicalProjection(set aggregate.ContributionSet) (string, error) {
	items := set.Contributions()
	if len(items) != 1 {
		return "", mcpCodecFailure(nil, aggregate.CodecFailureCanonicalInvalid, "")
	}
	selection, err := aggregate.NewSelection([]aggregate.ProjectionContract{set.Contract()})
	if err != nil {
		return "", err
	}
	operations, selected, failure := codec.selectedProjections(aggregate.AbsentDocument(), selection)
	if failure != nil {
		return "", failure
	}
	entry := items[0].Contribution().CanonicalContribution()
	projection := selected[0]
	// With no host entry, the comparison only decodes and validates the desired
	// server entry. No enclosing JSON or TOML file needs to be rendered.
	if _, err := operations.compareCanonicalEntry(nil, projection.serverID, []byte(entry)); err != nil {
		return "", mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, projection.contentPath)
	}
	return entry, nil
}

func (mcpProjectionCodec) MaximumDocumentBytes() int64 { return maximumDocumentBytes }

func (codec mcpProjectionCodec) RewriteLayout(selection aggregate.Selection) (string, []output.KeyPath, error) {
	operations, _, failure := codec.selectedProjections(aggregate.AbsentDocument(), selection)
	if failure != nil {
		return "", nil, failure
	}
	area, err := operations.Placement().NativeKeyPrefix()
	if err != nil {
		return "", nil, err
	}
	return operations.syntax.String(), []output.KeyPath{area}, nil
}

func (codec mcpProjectionCodec) Read(document aggregate.Document, selection aggregate.Selection) (aggregate.Snapshot, *aggregate.CodecFailure) {
	content := document.Content()
	if err := validateMCPDocumentSize(content); err != nil {
		return aggregate.Snapshot{}, mcpCodecFailure(err, aggregate.CodecFailureDocumentMalformed, "")
	}
	operations, selected, failure := codec.selectedProjections(document, selection)
	if failure != nil {
		return aggregate.Snapshot{}, failure
	}
	serverIDs := mcpSelectedServerIDs(selected)
	observation, err := operations.ObserveCanonicalEntries(content, serverIDs)
	if err != nil {
		return aggregate.Snapshot{}, mcpCodecFailure(err, aggregate.CodecFailureEquivalenceUndefined, "")
	}
	snapshot, err := mcpSnapshotFromObservation(document.Exists(), selection, selected, observation)
	if err != nil {
		return aggregate.Snapshot{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	return snapshot, nil
}

func (codec mcpProjectionCodec) ClassifyContributionOccupancy(
	state aggregate.ProjectionState,
	contributions aggregate.ContributionSet,
) (aggregate.ContributionOccupancySet, error) {
	if err := state.Validate(); err != nil {
		return aggregate.ContributionOccupancySet{}, err
	}
	items := contributions.Contributions()
	if len(items) != 1 || state.Contract().CodecContractID() != codec.contractID ||
		!state.Contract().Equal(contributions.Contract()) {
		return aggregate.ContributionOccupancySet{}, fmt.Errorf(
			"MCP contribution observation requires one subject with the selected projection contract",
		)
	}
	if err := codec.ValidateContributions(contributions); err != nil {
		return aggregate.ContributionOccupancySet{}, err
	}
	occupancy := aggregate.ContributionAbsent
	if state.Present() && state.DeclaredProjection() == items[0].Contribution().CanonicalContribution() {
		occupancy = aggregate.ContributionPresent
	}
	return aggregate.NewUniformContributionOccupancySet(contributions, occupancy)
}

func (codec mcpProjectionCodec) Render(document aggregate.Document, plan aggregate.Plan) (aggregate.RenderedDocument, *aggregate.CodecFailure) {
	source := document.Content()
	if err := validateMCPDocumentSize(source); err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureDocumentMalformed, "")
	}
	selection, err := plan.Before().Selection()
	if err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	operations, selected, failure := codec.selectedProjections(document, selection)
	if failure != nil {
		return aggregate.RenderedDocument{}, failure
	}
	if document.Exists() != plan.Before().DocumentExisted() {
		return aggregate.RenderedDocument{}, mcpCodecFailure(
			fmt.Errorf("MCP plan document presence differs from candidate"),
			aggregate.CodecFailureCanonicalInvalid,
			"",
		)
	}
	mutations, failure := mcpMutationsForPlan(selected, plan)
	if failure != nil {
		return aggregate.RenderedDocument{}, failure
	}
	if len(mutations) == 0 {
		rendered, err := aggregate.NewRenderedDocument(document, plan, plan.Before())
		if err != nil {
			return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
		}
		return rendered, nil
	}
	content, err := operations.FoldMutations(source, mutations)
	if err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	if err := validateMCPDocumentSize(content); err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	if err := operations.VerifyMutations(content, mutations); err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	candidate := aggregate.ExistingDocument(content)
	observation, err := operations.ObserveCanonicalEntries(content, mcpSelectedServerIDs(selected))
	if err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	expected, err := mcpSnapshotFromObservation(true, selection, selected, observation)
	if err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	rendered, err := aggregate.NewRenderedDocument(candidate, plan, expected)
	if err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	return rendered, nil
}

func (codec mcpProjectionCodec) Restore(document aggregate.Document, baseline aggregate.Snapshot) (aggregate.RenderedDocument, *aggregate.CodecFailure) {
	source := document.Content()
	if err := validateMCPDocumentSize(source); err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureDocumentMalformed, "")
	}
	selection, err := baseline.Selection()
	if err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	operations, selected, failure := codec.selectedProjections(document, selection)
	if failure != nil {
		return aggregate.RenderedDocument{}, failure
	}
	baselineStates := baseline.States()
	parentExistedBefore := baselineStates[0].ParentPresent()
	mutations := make([]MCPProjectionMutation, 0, len(selected))
	for index, projection := range selected {
		state := baselineStates[index]
		if state.ParentPresent() != parentExistedBefore {
			return aggregate.RenderedDocument{}, mcpCodecFailure(
				fmt.Errorf("MCP recovery baseline has inconsistent parent presence"),
				aggregate.CodecFailureCanonicalInvalid,
				projection.contentPath,
			)
		}
		var mutation MCPProjectionMutation
		if state.Present() {
			mutation, err = NewMCPProjectionUpsert(
				projection.serverID,
				[]byte(state.CanonicalProjection()),
			)
		} else {
			mutation, err = NewMCPProjectionRemoval(projection.serverID)
		}
		if err != nil {
			return aggregate.RenderedDocument{}, mcpCodecFailure(
				err,
				aggregate.CodecFailureCanonicalInvalid,
				projection.contentPath,
			)
		}
		mutations = append(mutations, mutation)
	}
	content, keepDocument, err := operations.RestoreMutations(
		source,
		mutations,
		parentExistedBefore,
	)
	if err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	if err := validateMCPDocumentSize(content); err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	candidate := aggregate.AbsentDocument()
	if keepDocument {
		candidate = aggregate.ExistingDocument(content)
	}
	observation, err := operations.ObserveCanonicalEntries(
		candidate.Content(),
		mcpSelectedServerIDs(selected),
	)
	if err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	expected, err := mcpSnapshotFromObservation(
		candidate.Exists(),
		selection,
		selected,
		observation,
	)
	if err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	restored, err := aggregate.NewRestoredDocumentWithExpected(candidate, baseline, expected)
	if err != nil {
		return aggregate.RenderedDocument{}, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	return restored, nil
}

func validateMCPDocumentSize(content []byte) error {
	return validateMCPDocumentByteCount(int64(len(content)))
}

func validateMCPDocumentByteCount(bytes int64) error {
	if bytes > maximumDocumentBytes {
		return fmt.Errorf("MCP host document exceeds %d bytes", maximumDocumentBytes)
	}
	return nil
}

func (codec mcpProjectionCodec) selectedProjections(
	document aggregate.Document,
	selection aggregate.Selection,
) (MCPPlacementOperations, []mcpSelectedProjection, *aggregate.CodecFailure) {
	if err := document.Validate(); err != nil || selection.CodecContractID() != codec.ContractID() {
		return MCPPlacementOperations{}, nil, mcpCodecFailure(err, aggregate.CodecFailureCanonicalInvalid, "")
	}
	contracts := selection.Contracts()
	if len(contracts) == 0 {
		return MCPPlacementOperations{}, nil, mcpCodecFailure(
			fmt.Errorf("MCP selection is empty"), aggregate.CodecFailureCanonicalInvalid, "",
		)
	}
	firstPath, err := contracts[0].Address().LegacyContentPath()
	if err != nil {
		return MCPPlacementOperations{}, nil, mcpCodecFailure(err, aggregate.CodecFailureSelectedShapeUnsupported, "")
	}
	placementID := aggregate.MCPPlacementID(contracts[0].Address().PlacementID())
	operations, ok := ImplementedMCPPlacementOperationsForContract(placementID, codec.ContractID())
	if !ok || operations.Placement().CodecContractID() != codec.ContractID() {
		return MCPPlacementOperations{}, nil, mcpCodecFailure(
			fmt.Errorf("MCP selection placement does not implement codec contract"),
			aggregate.CodecFailureSelectedShapeUnsupported, firstPath,
		)
	}
	placement := operations.Placement()
	selected := make([]mcpSelectedProjection, 0, len(contracts))
	for _, contract := range contracts {
		address := contract.Address()
		contentPath, err := address.LegacyContentPath()
		if err != nil {
			return MCPPlacementOperations{}, nil, mcpCodecFailure(err, aggregate.CodecFailureSelectedShapeUnsupported, "")
		}
		serverID, ok := operations.ServerIDFromContentPath(contentPath)
		if !ok {
			return MCPPlacementOperations{}, nil, mcpCodecFailure(
				fmt.Errorf("MCP content path is outside its placement"),
				aggregate.CodecFailureSelectedShapeUnsupported, contentPath,
			)
		}
		if address.Document().Target() != placement.Target() ||
			address.Document().Scope() != placement.Scope() ||
			address.Document().AggregateRoot() != placement.ConfigPath() ||
			address.PlacementID() != string(placement.ID()) ||
			address.MergeUnit() != aggregate.MergeUnit(placement.MergeUnit()) ||
			contract.Cardinality() != aggregate.ContributionExclusive ||
			contract.SiblingRetention() != aggregate.SiblingRetention(placement.SiblingRetention()) ||
			contract.SiblingPreservation() != aggregate.PreserveSiblingsSemantic ||
			contract.Equivalence() != aggregate.EquivalenceCanonicalSemantic ||
			!slices.Equal(contract.ComparedFields(), placement.ComparedFields()) {
			return MCPPlacementOperations{}, nil, mcpCodecFailure(
				fmt.Errorf("MCP projection contract differs from its placement"),
				aggregate.CodecFailurePreservationUndefined, contentPath,
			)
		}
		selected = append(selected, mcpSelectedProjection{contract: contract, serverID: serverID, contentPath: contentPath})
	}
	return operations, selected, nil
}

func mcpMutationsForPlan(
	selected []mcpSelectedProjection,
	plan aggregate.Plan,
) ([]MCPProjectionMutation, *aggregate.CodecFailure) {
	intents := plan.Intents()
	if len(intents) != len(selected) {
		return nil, mcpCodecFailure(
			fmt.Errorf("MCP plan coverage differs from its selection"),
			aggregate.CodecFailureCanonicalInvalid,
			"",
		)
	}
	mutations := make([]MCPProjectionMutation, 0, len(intents))
	for index, intent := range intents {
		if intent.RetainsObserved() {
			continue
		}
		projection := selected[index]
		before := intent.Before()
		if !before.Contract().Equal(projection.contract) {
			return nil, mcpCodecFailure(
				fmt.Errorf("MCP intent contract differs from selection"),
				aggregate.CodecFailureCanonicalInvalid,
				projection.contentPath,
			)
		}
		desired, desiredPresent := intent.Desired()
		var (
			mutation MCPProjectionMutation
			err      error
		)
		switch {
		case !desiredPresent:
			mutation, err = NewMCPProjectionRemoval(projection.serverID)
		case len(desired.Contributions()) != 1:
			err = fmt.Errorf("exclusive MCP projection requires exactly one contribution")
		default:
			item := desired.Contributions()[0]
			if !item.Contribution().Contract().Equal(projection.contract) {
				err = fmt.Errorf("MCP desired contribution contract differs from selection")
				break
			}
			canonical := []byte(item.Contribution().CanonicalContribution())
			if before.Present() {
				mutation, err = NewMCPProjectionUpsert(projection.serverID, canonical)
			} else {
				mutation, err = NewMCPProjectionInsert(projection.serverID, canonical)
			}
		}
		if err != nil {
			return nil, mcpCodecFailure(
				err,
				aggregate.CodecFailureCanonicalInvalid,
				projection.contentPath,
			)
		}
		mutations = append(mutations, mutation)
	}
	return mutations, nil
}

func mcpSnapshotFromObservation(
	documentExisted bool,
	selection aggregate.Selection,
	selected []mcpSelectedProjection,
	observation MCPProjectionObservation,
) (aggregate.Snapshot, error) {
	states := make([]aggregate.ProjectionState, 0, len(selected))
	for _, projection := range selected {
		canonical, present, err := observation.CanonicalEntry(projection.serverID)
		if err != nil {
			return aggregate.Snapshot{}, err
		}
		state, err := aggregate.NewProjectionState(
			projection.contract,
			observation.ParentPresent(),
			present,
			string(canonical),
		)
		if err != nil {
			return aggregate.Snapshot{}, err
		}
		if present && projection.contract.CodecContractID() == aggregate.MCPCodecPiStdio {
			declared, err := piDeclaredProjection(projection.contract, projection.serverID, canonical)
			if err != nil {
				return aggregate.Snapshot{}, err
			}
			state, err = state.WithDeclaredProjection(string(declared))
			if err != nil {
				return aggregate.Snapshot{}, err
			}
		}
		states = append(states, state)
	}
	return aggregate.NewSnapshot(documentExisted, selection, states)
}

func mcpSelectedServerIDs(selected []mcpSelectedProjection) []string {
	result := make([]string, len(selected))
	for index, projection := range selected {
		result[index] = projection.serverID
	}
	return result
}

func mcpCodecFailure(
	err error,
	fallback aggregate.CodecFailureReason,
	contentPath aggregate.ContentPath,
) *aggregate.CodecFailure {
	if collision, ok := err.(*aggregate.CodecFailure); ok {
		return collision
	}
	reason := fallback
	if code, ok := MCPProjectionReasonCodeOf(err); ok {
		switch code {
		case MCPProjectionReasonConfigMalformed:
			reason = aggregate.CodecFailureDocumentMalformed
		case MCPProjectionReasonDuplicateKey:
			reason = aggregate.CodecFailureDuplicateKey
		case MCPProjectionReasonUnsupportedTransport:
			reason = aggregate.CodecFailureUnsupportedTransport
		case MCPProjectionReasonUnsupportedManagedField:
			reason = aggregate.CodecFailureUnsupportedManagedField
		case MCPProjectionReasonSecretLiteralForbidden:
			reason = aggregate.CodecFailureSecretLiteralForbidden
		case MCPProjectionReasonProjectionEquivalenceUndefined:
			reason = aggregate.CodecFailureEquivalenceUndefined
		case MCPProjectionReasonCanonicalInvalid:
			reason = aggregate.CodecFailureCanonicalInvalid
		case MCPProjectionReasonStaleAdapterContract:
			reason = aggregate.CodecFailureCanonicalInvalid
		case MCPProjectionReasonProviderDocumentLossy:
			reason = aggregate.CodecFailurePreservationUndefined
		}
	}
	failure, failureErr := aggregate.NewCodecFailureFromLegacy(reason, contentPath)
	if failureErr != nil {
		panic(failureErr)
	}
	return failure
}
