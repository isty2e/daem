package readiness

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/isty2e/daem/internal/assurance/observe"
	liveobserve "github.com/isty2e/daem/internal/assurance/observe/live"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/realization"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	topologyprojection "github.com/isty2e/daem/internal/topology/projection"
)

type pathSources map[entity.ID]pathSource

type pathSource struct {
	file *verifiedFile
	tree *MemberEvidence
}

type verifiedFile struct {
	view     access.View
	identity artifact.ExactIdentity
}

// DesiredFile ties a verified source to one assessed output digest. The
// source view is borrowed until the containing operation closes.
type DesiredFile struct {
	source   *verifiedFile
	expected artifact.ContentHash
}

func (file DesiredFile) Read(ctx context.Context, limit int64) ([]byte, error) {
	if file.source == nil {
		return nil, fmt.Errorf("missing verified comparison source")
	}
	content, err := file.source.view.ReadRootFileVerified(ctx, file.source.identity, limit)
	if err != nil {
		return nil, err
	}
	data := content.Bytes()
	if !file.expected.MatchesFile(data) {
		return nil, fmt.Errorf("desired content changed after planning")
	}
	return data, nil
}

// MemberEvidence distinguishes a verified empty set from a missing capture
// and a capture omitted because its digest budget ran out.
type MemberEvidence struct {
	Members artifact.TreeMembers
	Files   map[string][sha256.Size]byte
	Omitted bool
}

type SkillComparison struct {
	Installed, Desired MemberEvidence
}

type FileComparison struct {
	Live     *liveobserve.FileReadback
	Desired  DesiredFile
	Original *aggregate.Document
	Referent string
}

type PathComparison struct {
	Decision reconcile.ManagedPathDecision
	Observed observe.ManagedPathEvidence
	File     *FileComparison
	Skill    *SkillComparison
}

type ContributionComparison struct {
	Decision               reconcile.AggregateSubjectDecision
	Projection             *reconcile.AggregateProjectionDecision
	OwnershipBlocked       bool
	SelectedFile, Referent string
}

type InspectionComparisons struct {
	Contributions []ContributionComparison
	Paths         []PathComparison
}

func (assessment Assessment) inspectionComparisons(ctx context.Context, sources pathSources, native *NativeAssessmentInput, reads *liveobserve.Readbacks) (InspectionComparisons, error) {
	var result InspectionComparisons
	type route struct{ selected, referent string }
	routes := make(map[aggregate.DocumentAddress]route)
	for _, e := range assessment.NativeApproval {
		ref, exact := e.Authority.Reference()
		if !exact {
			continue
		}
		for _, addr := range e.Aliases {
			if request, err := e.AuthorityRequest(addr); err == nil {
				routes[addr] = route{request.Path, ref.Locator()}
			}
		}
	}
	for _, doc := range assessment.Reconciliation.Aggregates() {
		for _, projection := range doc.Projections() {
			for _, row := range projection.SubjectDecisions() {
				if err := ctx.Err(); err != nil {
					return InspectionComparisons{}, err
				}
				req := ContributionComparison{Decision: row}
				if _, managed := row.PreviousContribution(); managed {
					req.OwnershipBlocked = !assessment.Settings.CanCompare(row.Subject(), doc.DocumentAddress(), row.Footprint())
					if !req.OwnershipBlocked && allowsAggregateComparison(row) {
						route := routes[projection.Contract().Address().Document()]
						req.SelectedFile, req.Referent = route.selected, route.referent
						req.Projection = &projection
					}
				}
				result.Contributions = append(result.Contributions, req)
			}
		}
	}
	evidence := make(map[pathRequestKey]observe.ManagedPathEvidence, len(assessment.ManagedPathEvidence))
	for _, seen := range assessment.ManagedPathEvidence {
		evidence[pathRequestKey{seen.Subject(), seen.Destination()}] = seen
	}
	for _, row := range assessment.Reconciliation.ManagedPaths() {
		if err := ctx.Err(); err != nil {
			return InspectionComparisons{}, err
		}
		seen := evidence[pathRequestKey{row.Subject(), row.Destination()}]
		req := PathComparison{Decision: row, Observed: seen}
		req.bindInspection(sources, native, reads)
		result.Paths = append(result.Paths, req)
	}
	return result, nil
}

func allowsAggregateComparison(row reconcile.AggregateSubjectDecision) bool {
	if !row.IsBlocked() {
		return true
	}
	switch row.Reason() {
	case reconcile.ReasonDriftedOutput, reconcile.ReasonMissingOutput, reconcile.ReasonAggregateSiblingBlocked:
		return true
	default:
		return false
	}
}

func (req *PathComparison) bindInspection(sources pathSources, native *NativeAssessmentInput, reads *liveobserve.Readbacks) {
	row, seen := req.Decision, req.Observed
	previous, recorded := row.PreviousState()
	if !recorded || previous.Destination() != row.Destination() || previous.Scope() != row.Scope() ||
		row.PlacementMode() != realization.PathProjectionCopy || seen.Subject() != row.Subject() || seen.WrongKind() != "" ||
		row.Reason().IsOwnershipBlock() || row.IsBlocked() && row.Reason() != reconcile.ReasonDriftedOutput {
		return
	}
	id, ok := topologyprojection.EntityID(row.Subject())
	if !ok {
		return
	}
	source := sources[id]
	switch row.ContentKind() {
	case realization.PathProjectionDirectory:
		if source.tree == nil || !source.tree.Members.Equal(row.DesiredMembers()) {
			return
		}
		installed := previous.TreeMembers()
		if !installed.Known() {
			installed = seen.VerifiedMembers(previous.ContentHash())
		}
		files, omitted := reads.MemberDigests.Files(row.Subject().String() + "\x00" + row.Destination().String())
		req.Skill = &SkillComparison{Installed: MemberEvidence{Members: installed, Files: files, Omitted: omitted}, Desired: *source.tree}
	case realization.PathProjectionFile:
		if source.file == nil || row.DesiredHash() == "" {
			return
		}
		file := &FileComparison{Desired: DesiredFile{source.file, row.DesiredHash()}}
		if aggregate.IsAgentConfigDocumentSubject(row.Subject()) {
			document, referent, ok := native.ObservedWholeDocument(row.Subject(), row.Destination())
			if !ok || document.Exists() != seen.Exists() {
				return
			}
			file.Original, file.Referent = &document, referent
		} else if seen.Exists() {
			file.Live = reads.BindFile(row.Subject(), row.Destination())
		}
		req.File = file
	}
}

type CopyPreviews struct {
	Files       []CopyPreview
	Uninspected int
}

type CopyPreview struct {
	Decision reconcile.ManagedPathDecision
	Entity   entity.ID
	Desired  DesiredFile
	Current  *CopyBaseline
}

// CopyBaseline identifies the live side of an in-place replacement. Native
// files also need the selected route to recheck its referent.
type CopyBaseline struct {
	Entry      pathauthority.Exact
	Hash       artifact.ContentHash
	NativePath string
}

func (assessment Assessment) copyBaseline(row reconcile.ManagedPathDecision) (*CopyBaseline, error) {
	current := &CopyBaseline{Hash: row.LiveHash()}
	if aggregate.IsAgentConfigDocumentSubject(row.Subject()) {
		request, entry, err := assessment.WholeFileAuthority(row.Subject(), row.Destination())
		if err != nil {
			return nil, err
		}
		current.NativePath = request.Path
		current.Entry, _ = entry.Exact()
	} else {
		check, checked := assessment.OrdinaryClaimChecks().CheckFor(observe.PathUnit(row.Destination()))
		address, exact := check.Placement.ExactAddress()
		if checked && exact {
			current.Entry = address.PathAuthority()
		}
	}
	if current.Entry.IsZero() || current.Hash == "" {
		return nil, fmt.Errorf("missing live comparison evidence for %q", row.Destination())
	}
	return current, nil
}

// Count every visited decision against the diagnostic limit, including
// non-copies and rows for which there is no verified comparison input.
func (assessment Assessment) copyPreviews(ctx context.Context, sources pathSources) (CopyPreviews, error) {
	const maximumDecisions = 4_096
	rows, uninspected, err := assessment.Reconciliation.ManagedPathsUpTo(maximumDecisions)
	if err != nil {
		return CopyPreviews{}, err
	}
	result := CopyPreviews{Uninspected: uninspected}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return CopyPreviews{}, err
		}
		if (row.Kind() != reconcile.ManagedPathCreate && row.Kind() != reconcile.ManagedPathReplace) ||
			row.ContentKind() != realization.PathProjectionFile || row.PlacementMode() != realization.PathProjectionCopy {
			continue
		}
		id, ok := topologyprojection.EntityID(row.Subject())
		if !ok {
			return CopyPreviews{}, fmt.Errorf("managed file diff subject %q has no entity", row.Subject())
		}
		source := sources[id].file
		if source == nil || row.DesiredHash() == "" {
			continue
		}
		copy := CopyPreview{
			Decision: row, Entity: id, Desired: DesiredFile{source, row.DesiredHash()},
		}
		// Relocation replaces a record but creates a file at a vacant site.
		previous, recorded := row.PreviousState()
		if row.Kind() == reconcile.ManagedPathReplace && recorded &&
			previous.Scope() == row.Scope() && previous.Destination() == row.Destination() {
			copy.Current, err = assessment.copyBaseline(row)
			if err != nil {
				return CopyPreviews{}, err
			}
		}
		result.Files = append(result.Files, copy)
	}
	return result, nil
}
