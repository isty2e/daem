package record

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/isty2e/daem/internal/assurance/durable"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/assurance/stateauthority"
	journalnamespace "github.com/isty2e/daem/internal/effect/journal/namespace"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/encoding/jsonstrict"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/profile/configuration"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/topology"
)

const SelectedContributionVersion = 28

// SelectedContribution is a v28 journal carrying only selected semantic undo
// and independently requalifiable document routes; it is not a Native record.
type SelectedContribution struct{ wire selectedContributionWire }

type selectedContributionWire struct {
	Version            int                    `json:"version"`
	Purpose            string                 `json:"purpose"`
	ID                 string                 `json:"operation_id"`
	Owner              recoveryStateAuthority `json:"owner"`
	Before             string                 `json:"state_before"`
	After              string                 `json:"state_after"`
	Placements         []SelectedPlacement    `json:"placements"`
	ClaudeHookSettings string                 `json:"claude_hook_settings,omitempty"`
}

// SelectedPlacement is a physical consumer set and one selected contribution.
// Neither the route nor the claim witnesses grant live authority.
type SelectedPlacement struct {
	Physical pathAuthorityDTO          `json:"physical"`
	Writer   native17Writer            `json:"writer"`
	Aliases  []selectedAlias           `json:"aliases"`
	Roots    []native17Root            `json:"roots"`
	Manifest nativeRootReference       `json:"manifest"`
	Subject  string                    `json:"subject"`
	Contract recoveryAggregateContract `json:"contract"`
	Recorded string                    `json:"recorded"`
	Desired  string                    `json:"desired"`
	Proof    json.RawMessage           `json:"proof"`
}

type selectedAlias struct {
	Address    recoveryDocumentAliasRef `json:"address"`
	Root       nativeRootReference      `json:"root"`
	Coordinate nativeCoordinate         `json:"coordinate"`
	Policy     string                   `json:"policy"`
}

func CaptureSelectedPlacement(ctx context.Context, namespace journalnamespace.DocumentNamespace, before, after durable.ManagedAggregateState, proof json.RawMessage, budget *physicalwork.Budget) (SelectedPlacement, error) {
	if ctx == nil || budget == nil || before.Subject() != after.Subject() || !before.Contribution().Contract().Equal(after.Contribution().Contract()) {
		return SelectedPlacement{}, fmt.Errorf("selected document splice requires the same recorded subject and placement")
	}
	if err := namespace.RequireCompletePhysicalRules(); err != nil {
		return SelectedPlacement{}, err
	}
	physical, present := namespace.Observation().Exact()
	if !present {
		return SelectedPlacement{}, fmt.Errorf("selected document does not have exact recorded placement")
	}
	contract, err := persistedAggregateContract(before.Contribution().Contract())
	if err != nil {
		return SelectedPlacement{}, err
	}
	qualified, err := namespace.QualifyRoots(ctx, budget)
	if err != nil {
		return SelectedPlacement{}, err
	}
	manifest, present := qualified.Manifest()
	if !present {
		return SelectedPlacement{}, fmt.Errorf("selected document requires the retained workspace root")
	}
	pin := namespace.WriterPin()
	writer, present := pin.RootReference()
	if !present {
		return SelectedPlacement{}, fmt.Errorf("selected document requires a bound writer route")
	}
	p := SelectedPlacement{
		Physical: *persistedPathAuthority(physical), Manifest: persistedRootReference(manifest.RootReference()),
		Writer:  native17Writer{Root: persistedRootReference(writer), Coordinate: persistedCoordinate(pin.Coordinate())},
		Subject: before.Subject().String(), Contract: *contract, Recorded: before.Contribution().CanonicalContribution(),
		Desired: after.Contribution().CanonicalContribution(), Proof: slices.Clone(proof),
	}
	wanted := map[output.RootReference]bool{writer: true, manifest.RootReference(): true}
	for _, alias := range namespace.Aliases() {
		binding, present := alias.Binding()
		if !present {
			return SelectedPlacement{}, fmt.Errorf("selected document alias does not retain its binding policy")
		}
		p.Aliases = append(p.Aliases, selectedAlias{persistedDocumentAlias(alias.Address()), persistedRootReference(binding.RootReference()), persistedCoordinate(binding.Coordinate()), binding.PolicyID()})
		wanted[binding.RootReference()] = true
	}
	for ref := range wanted {
		grant, present := qualified.Selection(ref)
		if !present || configuration.NativeRootIsOwnedPoint(ref) {
			return SelectedPlacement{}, fmt.Errorf("selected document lacks an independently selectable root")
		}
		alternative, _ := grant.PointAlternative()
		root, err := NewRootCapture(ref, grant.Provenance(), alternative)
		if err != nil {
			return SelectedPlacement{}, err
		}
		p.Roots = append(p.Roots, root.row)
	}
	slices.SortFunc(p.Roots, func(a, b native17Root) int {
		x, _ := a.Reference.canonical()
		y, _ := b.Reference.canonical()
		return output.RootReference.Compare(x, y)
	})
	return p, p.validate()
}

func (p SelectedPlacement) PathAuthority() (pathauthority.Exact, error) {
	return canonicalPathAuthority(p.Physical)
}

func (p SelectedPlacement) Contributors() (durable.ManagedAggregateState, durable.ManagedAggregateState, error) {
	subject, err := topology.ParseSubjectID(p.Subject)
	if err != nil {
		return durable.ManagedAggregateState{}, durable.ManagedAggregateState{}, err
	}
	contract, err := p.Contract.canonical()
	if err != nil {
		return durable.ManagedAggregateState{}, durable.ManagedAggregateState{}, err
	}
	newState := func(value string) (durable.ManagedAggregateState, error) {
		contribution, err := aggregate.NewManagedContribution(contract, value)
		if err != nil {
			return durable.ManagedAggregateState{}, err
		}
		return durable.NewManagedAggregateState(subject, contribution)
	}
	before, err := newState(p.Recorded)
	if err != nil {
		return durable.ManagedAggregateState{}, durable.ManagedAggregateState{}, err
	}
	after, err := newState(p.Desired)
	return before, after, err
}

type SelectedRoot struct {
	Reference   output.RootReference
	Alternative configuration.PointAlternative
	Manifest    bool
	Provenance  rootedpath.AuthorityProvenance
}

func (p SelectedPlacement) RootEvidence() ([]SelectedRoot, error) {
	manifest, err := p.Manifest.canonical()
	if err != nil {
		return nil, err
	}
	out := make([]SelectedRoot, 0, len(p.Roots))
	seen := map[output.RootReference]bool{}
	for _, root := range p.Roots {
		ref, err := root.Reference.canonical()
		if err != nil {
			return nil, err
		}
		if seen[ref] || configuration.NativeRootIsOwnedPoint(ref) {
			return nil, fmt.Errorf("selected root is repeated or not independently selectable")
		}
		seen[ref] = true
		provenance, err := root.Provenance.canonical()
		if err != nil {
			return nil, err
		}
		capture, err := NewRootCapture(ref, provenance, configuration.PointAlternative(root.Alternative))
		if err != nil || capture.row != root {
			return nil, fmt.Errorf("selected root evidence is not canonical")
		}
		out = append(out, SelectedRoot{ref, configuration.PointAlternative(root.Alternative), ref == manifest, provenance})
	}
	if !seen[manifest] || manifest.Identity() != configuration.ProjectRootIdentity {
		return nil, fmt.Errorf("selected journal has no manifest root")
	}
	return out, nil
}

func (p SelectedPlacement) NamespaceEvidence() ([]journalnamespace.RecordedAlias, journalnamespace.WriterPin, error) {
	root, err := p.Writer.Root.canonical()
	if err != nil {
		return nil, journalnamespace.WriterPin{}, err
	}
	coordinate, err := p.Writer.Coordinate.canonical()
	if err != nil {
		return nil, journalnamespace.WriterPin{}, err
	}
	var pin journalnamespace.WriterPin
	roots, err := p.RootEvidence()
	if err != nil {
		return nil, pin, err
	}
	for _, candidate := range roots {
		if candidate.Reference == root {
			pin, err = journalnamespace.NewBoundWriterPin(root, candidate.Provenance, coordinate)
			if err != nil {
				return nil, pin, err
			}
		}
	}
	if err := pin.Validate(); err != nil || p.Writer.Spelling != "" {
		return nil, pin, fmt.Errorf("selected document writer has no valid root pin")
	}
	aliases := make([]journalnamespace.RecordedAlias, 0, len(p.Aliases))
	seen := map[aggregate.DocumentAddress]bool{}
	manifest, _ := p.Manifest.canonical()
	usedRoots := map[output.RootReference]bool{manifest: true, root: true}
	for _, alias := range p.Aliases {
		address, err := alias.Address.canonical()
		if err != nil {
			return nil, pin, err
		}
		if seen[address] {
			return nil, pin, fmt.Errorf("selected document repeats an alias")
		}
		seen[address] = true
		ref, err := alias.Root.canonical()
		if err != nil {
			return nil, pin, err
		}
		if !slices.ContainsFunc(roots, func(root SelectedRoot) bool { return root.Reference == ref }) {
			return nil, pin, fmt.Errorf("selected alias has no pinned root")
		}
		usedRoots[ref] = true
		coord, err := alias.Coordinate.canonical()
		if err != nil {
			return nil, pin, err
		}
		binding, err := configuration.AdmitRecordedAliasBinding(configuration.AliasInput{Target: address.Target(), Scope: address.Scope(), Destination: address.AggregateRoot()}, ref, coord, alias.Policy)
		if err != nil {
			return nil, pin, err
		}
		aliases = append(aliases, journalnamespace.RecordedAlias{Address: address, Binding: binding})
	}
	if len(usedRoots) != len(roots) {
		return nil, pin, fmt.Errorf("selected document records unused root evidence")
	}
	before, _, err := p.Contributors()
	if err != nil {
		return nil, pin, err
	}
	contract := before.Contribution().Contract()
	if _, hook := aggregate.HookPlacementForCodec(contract.CodecContractID()); !hook {
		if _, mcp := aggregate.MCPPlacementForCodec(aggregate.MCPPlacementID(contract.Address().PlacementID()), contract.CodecContractID()); !mcp {
			return nil, pin, fmt.Errorf("selected journal does not support the recorded contribution family")
		}
	}
	if !seen[contract.Address().Document()] {
		return nil, pin, fmt.Errorf("selected contribution is not a member of its recorded document")
	}
	return aliases, pin, nil
}

func (p SelectedPlacement) validate() error {
	if _, err := p.PathAuthority(); err != nil {
		return err
	}
	if _, _, err := p.NamespaceEvidence(); err != nil {
		return err
	}
	if len(p.Proof) == 0 || string(p.Proof) == "null" {
		return nil // A record-only placement has no host compensation.
	}
	return jsonstrict.ValidateRecord(p.Proof, "selected contribution compensation", MaximumJSONDepth)
}

func NewSelectedContribution(id string, owner stateauthority.Authority, before, after durable.Snapshot, placements []SelectedPlacement, codec durable.SnapshotEncoder) (SelectedContribution, error) {
	r := SelectedContribution{wire: selectedContributionWire{Version: SelectedContributionVersion, Purpose: "selected-contribution", ID: id, Before: "", After: "", Owner: recoveryStateAuthority{StatefileAuthority: *persistedPathAuthority(owner.StatefileAuthority()), ManifestPath: owner.ManifestPath()}, Placements: cloneSelectedPlacements(placements)}}
	if codec == nil {
		return SelectedContribution{}, ErrStateCodecRequired
	}
	if err := verifySelectedTransition(before, after, placements, codec); err != nil {
		return SelectedContribution{}, err
	}
	a, err := codec.Encode(before)
	if err != nil {
		return SelectedContribution{}, err
	}
	b, err := codec.Encode(after)
	if err != nil {
		return SelectedContribution{}, err
	}
	r.wire.Before, r.wire.After = Fingerprint(a), Fingerprint(b)
	for _, p := range placements {
		if p.Contract.CodecContractID == string(aggregate.HookCodecClaudeGlobal) {
			r.wire.ClaudeHookSettings = before.ClaudeHookSettings().Path()
		}
	}
	return r, r.Validate()
}

func (r SelectedContribution) OperationID() string { return r.wire.ID }
func (r SelectedContribution) Placements() []SelectedPlacement {
	return cloneSelectedPlacements(r.wire.Placements)
}

func cloneSelectedPlacements(placements []SelectedPlacement) []SelectedPlacement {
	out := slices.Clone(placements)
	for i := range out {
		p := &out[i]
		p.Aliases = slices.Clone(p.Aliases)
		p.Roots = slices.Clone(p.Roots)
		p.Proof = slices.Clone(p.Proof)
	}
	return out
}

func (r SelectedContribution) Owner() (stateauthority.Authority, error) {
	return r.wire.Owner.canonical()
}

func (r SelectedContribution) ClaudeHookPlacement() (durable.ClaudeHookSettings, error) {
	if r.wire.ClaudeHookSettings == "" {
		return durable.ClaudeHookSettings{}, nil
	}
	return durable.NewClaudeHookSettings(r.wire.ClaudeHookSettings)
}

func DecodeSelectedContribution(data []byte) (SelectedContribution, error) {
	if int64(len(data)) > MaximumBytes {
		return SelectedContribution{}, fmt.Errorf("selected contribution journal exceeds its record budget")
	}
	version, err := jsonstrict.ValidateVersionedObject(data, "selected contribution journal", MaximumJSONDepth)
	if err != nil {
		return SelectedContribution{}, err
	}
	if version != SelectedContributionVersion {
		return SelectedContribution{}, UnsupportedVersion(version)
	}
	var wire selectedContributionWire
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return SelectedContribution{}, err
	}
	r := SelectedContribution{wire: wire}
	return r, r.Validate()
}

func (r SelectedContribution) Validate() error {
	if r.wire.Version != SelectedContributionVersion || r.wire.Purpose != "selected-contribution" || len(r.wire.Placements) == 0 || len(r.wire.Placements) > 64 {
		return fmt.Errorf("invalid selected contribution journal")
	}
	if !IsSafeOperationID(r.wire.ID) || artifact.ContentHash(r.wire.Before).Validate() != nil || artifact.ContentHash(r.wire.After).Validate() != nil {
		return fmt.Errorf("invalid selected contribution fence or operation")
	}
	if _, err := r.Owner(); err != nil {
		return err
	}
	if _, err := r.ClaudeHookPlacement(); err != nil {
		return err
	}
	for i, p := range r.wire.Placements {
		if err := p.validate(); err != nil {
			return err
		}
		physical, _ := p.PathAuthority()
		for _, prior := range r.wire.Placements[:i] {
			other, _ := prior.PathAuthority()
			if prior.Subject == p.Subject || physical.MayOverlap(other) {
				return fmt.Errorf("selected journal placements overlap or repeat a subject")
			}
		}
	}
	return nil
}

func (r SelectedContribution) Encode() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(r.wire)
	if int64(len(data)) > MaximumBytes {
		return nil, fmt.Errorf("selected contribution journal exceeds its record budget")
	}
	return data, err
}

// StateBoundary refuses a partial or third image. A matching prepared marker
// records completed effects at either terminal image, including rollback at
// the before image and success when the before and after images are identical.
func (r SelectedContribution) StateBoundary(snapshot durable.Snapshot, codec durable.SnapshotEncoder, prepared bool) (bool, error) {
	if codec == nil {
		return false, ErrStateCodecRequired
	}
	content, err := codec.Encode(snapshot)
	if err != nil {
		return false, err
	}
	digest := Fingerprint(content)
	before, after := digest == r.wire.Before, digest == r.wire.After
	if !before && !after {
		return false, fmt.Errorf("selected contribution management state does not match the required fence")
	}
	if err := r.validateState(snapshot, after && (!before || prepared)); err != nil {
		return false, err
	}
	return prepared || after && !before, nil
}

func (r SelectedContribution) RequireTerminalState(snapshot durable.Snapshot, codec durable.SnapshotEncoder, published bool) error {
	if codec == nil {
		return ErrStateCodecRequired
	}
	content, err := codec.Encode(snapshot)
	if err != nil {
		return err
	}
	want := r.wire.Before
	if published {
		want = r.wire.After
	}
	if Fingerprint(content) != want {
		return fmt.Errorf("selected contribution has not reached its terminal state fence")
	}
	return r.validateState(snapshot, published)
}

func (r SelectedContribution) validateState(snapshot durable.Snapshot, after bool) error {
	rows := snapshot.ManagedAggregates()
	for _, p := range r.wire.Placements {
		if p.Contract.CodecContractID == string(aggregate.HookCodecClaudeGlobal) && snapshot.ClaudeHookSettings().Path() != r.wire.ClaudeHookSettings {
			return fmt.Errorf("selected Claude hook lookup does not match its management fence")
		}
		prev, next, err := p.Contributors()
		if err != nil {
			return err
		}
		if after {
			prev = next
		}
		if !slices.ContainsFunc(rows, prev.Equal) {
			return fmt.Errorf("selected contribution does not match its state fence")
		}
	}
	return nil
}

func verifySelectedTransition(before, after durable.Snapshot, placements []SelectedPlacement, codec durable.SnapshotEncoder) error {
	// A current, record-only placement may also update management state without
	// a document proof, but unrelated management work may not share the fence.
	rows := before.ManagedAggregates()
	for _, p := range placements {
		old, next, err := p.Contributors()
		if err != nil {
			return err
		}
		index := slices.IndexFunc(rows, old.Equal)
		if index < 0 {
			return fmt.Errorf("selected contribution is not in the prior management state")
		}
		rows[index] = next
	}
	expected, err := before.WithManagedAggregates(rows)
	if err != nil {
		return err
	}
	x, err := codec.Encode(expected)
	if err != nil {
		return err
	}
	y, err := codec.Encode(after)
	if err != nil {
		return err
	}
	if Fingerprint(x) != Fingerprint(y) {
		return fmt.Errorf("management successor changes unselected effects")
	}
	return nil
}
