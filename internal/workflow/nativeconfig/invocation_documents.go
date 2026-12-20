package nativeconfig

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	lockobserve "github.com/isty2e/daem/internal/assurance/observe/lock"
	relationhost "github.com/isty2e/daem/internal/assurance/observe/relation/host"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/effect/workmeasure"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/reconcile/build/setting"
	"github.com/isty2e/daem/internal/workflow/readiness"
)

var (
	ErrInvocationKeyChanged     = errors.New("selected settings changed during host invocation")
	ErrInvocationOutsideChanged = errors.New("host invocation changed settings outside its rewrite area")
)

type invocationKey struct {
	document aggregate.DocumentAddress
	path     output.KeyPath
	value    configdocument.Value
}

type invocationLayout struct {
	layout  rootedpath.PathLayout
	aliases []aggregate.DocumentAddress
}

type invocationRead struct {
	invocationLayout
	syntax configdocument.Syntax
}

// InvocationDocuments retains key intent, whole-file preservation scopes and
// observation layouts, not mutation authority or an executable command.
type InvocationDocuments struct {
	keys      []invocationKey
	documents []invocationRead
	whole     []invocationLayout
}

type InvocationBaseline struct {
	documents map[aggregate.DocumentAddress]configdocument.Document
	whole     map[aggregate.DocumentAddress]aggregate.Document
}

// PrepareRefreshDocuments checks prior settlement and the live baseline before
// offering protection for a host command that runs without an Apply prefix.
func PrepareRefreshDocuments(ctx context.Context, input readiness.NativeAssessmentInput, sources []lockobserve.NativeSourceObservation) (InvocationDocuments, setting.Preservation, error) {
	protection, err := readiness.RefreshPreservation(ctx, input, sources)
	if err != nil {
		return InvocationDocuments{}, setting.Preservation{}, err
	}
	documents, err := PrepareInvocationDocuments(ctx, input, protection)
	if err != nil {
		return InvocationDocuments{}, setting.Preservation{}, err
	}
	baseline, err := documents.Read(ctx, input.Budget)
	if err != nil {
		return InvocationDocuments{}, setting.Preservation{}, err
	}
	if err := documents.Qualify(ctx, baseline, baseline, relationhost.NativeSettingsRewrites{}); err != nil {
		return InvocationDocuments{}, setting.Preservation{}, err
	}
	return documents, protection, nil
}

func PrepareInvocationDocuments(ctx context.Context, input readiness.NativeAssessmentInput, protection setting.Preservation) (InvocationDocuments, error) {
	if ctx == nil || input.Documents == nil || input.Budget == nil {
		return InvocationDocuments{}, fmt.Errorf("native invocation documents require retained input and allocation")
	}
	var result InvocationDocuments
	for _, key := range protection.Keys() {
		address := key.Value.Address()
		syntax, err := configdocument.ParseSyntax(string(key.Grammar))
		if err != nil {
			return InvocationDocuments{}, err
		}
		value, err := configdocument.DecodeValue(ctx, syntax, key.Value.CanonicalContribution(), DocumentLimits())
		if err != nil {
			return InvocationDocuments{}, err
		}
		result.keys = append(result.keys, invocationKey{document: address.Document(), path: address.KeyPath(), value: value})
	}
	for _, namespace := range input.Documents.Evidence().Namespaces() {
		aliases := namespace.Addresses()
		request, err := namespace.Aliases()[0].PhysicalAuthorityRequest()
		if err != nil {
			return InvocationDocuments{}, err
		}
		layout, err := rootedpath.CaptureDirectoryEntryLayoutBounded(request.Path, physicalwork.MaximumPhysicalPathDepth, input.Budget)
		if err != nil {
			return InvocationDocuments{}, err
		}
		selected := invocationLayout{layout: layout, aliases: aliases}
		if protection.Whole(aliases) {
			result.whole = append(result.whole, selected)
			continue
		}
		grammar, err := protection.Grammar(aliases)
		if err != nil {
			return InvocationDocuments{}, err
		}
		syntax, err := configdocument.ParseSyntax(string(grammar))
		if err != nil {
			return InvocationDocuments{}, err
		}
		result.documents = append(result.documents, invocationRead{invocationLayout: selected, syntax: syntax})
	}
	return result, ctx.Err()
}

func (documents InvocationDocuments) ReserveReads(budget *physicalwork.Budget, extra physicalwork.InvocationWork) (physicalwork.InvocationWorkReservation, error) {
	var work invocationReadWork
	layouts := slices.Clone(documents.whole)
	for _, document := range documents.documents {
		layouts = append(layouts, document.invocationLayout)
	}
	for range 2 {
		for _, document := range layouts {
			if err := document.layout.ReserveDestinationCapture(physicalwork.MaximumPhysicalPathDepth, &work); err != nil {
				return physicalwork.InvocationWorkReservation{}, err
			}
			if err := document.layout.ReserveDestinationAccess(physicalwork.MaximumPhysicalPathDepth, &work); err != nil {
				return physicalwork.InvocationWorkReservation{}, err
			}
			work.bytes += DocumentLimits().MaximumBytes
		}
	}
	content, err := workmeasure.NewArtifactWork(work.entries, work.bytes)
	if err != nil {
		return physicalwork.InvocationWorkReservation{}, err
	}
	compiled, err := physicalwork.NewInvocationWork(work.paths, content)
	if err != nil {
		return physicalwork.InvocationWorkReservation{}, err
	}
	compiled, err = compiled.Plus(extra)
	if err != nil {
		return physicalwork.InvocationWorkReservation{}, err
	}
	return budget.ReserveInvocation(compiled, physicalwork.InvocationWork{})
}

type invocationReadWork struct {
	paths   []int
	entries int
	bytes   int64
}

func (work *invocationReadWork) AdmitPathComponents(count int) error {
	work.paths = append(work.paths, count)
	return nil
}

func (work *invocationReadWork) AdmitPhysicalWork(paths, entries int, bytes int64) error {
	work.paths = append(work.paths, paths)
	work.entries += entries
	work.bytes += bytes
	return nil
}

func (documents InvocationDocuments) Read(ctx context.Context, budget *physicalwork.Budget) (InvocationBaseline, error) {
	result := InvocationBaseline{documents: make(map[aggregate.DocumentAddress]configdocument.Document), whole: make(map[aggregate.DocumentAddress]aggregate.Document)}
	for _, selected := range documents.documents {
		document, err := selected.read(ctx, budget)
		if err != nil {
			return InvocationBaseline{}, err
		}
		for _, alias := range selected.aliases {
			result.documents[alias] = document
		}
	}
	for _, selected := range documents.whole {
		document, err := selected.read(ctx, budget)
		if err != nil {
			return InvocationBaseline{}, err
		}
		for _, alias := range selected.aliases {
			result.whole[alias] = document
		}
	}
	return result, ctx.Err()
}

func (selected invocationRead) read(ctx context.Context, budget *physicalwork.Budget) (configdocument.Document, error) {
	document, err := selected.invocationLayout.read(ctx, budget)
	if err != nil {
		return configdocument.Document{}, err
	}
	if !document.Exists() {
		return configdocument.Absent(selected.syntax, DocumentLimits())
	}
	return configdocument.Parse(ctx, document.Content(), selected.syntax, DocumentLimits())
}

func (selected invocationLayout) read(ctx context.Context, budget *physicalwork.Budget) (document aggregate.Document, returnErr error) {
	root, destination, err := selected.layout.CaptureDestinationBounded(physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		return document, err
	}
	defer func() { returnErr = errors.Join(returnErr, root.Close()) }()
	capability, err := root.AcquireBounded(destination, physicalwork.MaximumPhysicalPathDepth, budget)
	if err != nil {
		return document, err
	}
	content, _, _, readErr := storagecommit.ReadRootedRegularFileUpTo(ctx, capability, DocumentLimits().MaximumBytes)
	closeErr := capability.Close()
	charged := int64(len(content))
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		charged = DocumentLimits().MaximumBytes
	}
	work, err := workmeasure.NewArtifactWork(0, charged)
	if err == nil {
		err = budget.AdmitTree(work)
	}
	if err := errors.Join(closeErr, err, ctx.Err()); err != nil {
		return document, err
	}
	if errors.Is(readErr, fs.ErrNotExist) {
		return aggregate.AbsentDocument(), nil
	}
	if readErr != nil {
		return document, readErr
	}
	return aggregate.ExistingDocument(content), nil
}

func (documents InvocationDocuments) Qualify(ctx context.Context, before, after InvocationBaseline, rewrites relationhost.NativeSettingsRewrites) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(before.whole) != len(after.whole) {
		return fmt.Errorf("%w: whole-file membership changed", ErrInvocationOutsideChanged)
	}
	for _, selected := range documents.whole {
		for _, alias := range selected.aliases {
			if _, present := before.whole[alias]; !present {
				return fmt.Errorf("%w: whole file was not observed", ErrInvocationOutsideChanged)
			}
		}
	}
	for alias, original := range before.whole {
		current, present := after.whole[alias]
		if !present || !original.Equal(current) {
			return fmt.Errorf("%w: whole file %q changed", ErrInvocationOutsideChanged, alias.AggregateRoot())
		}
	}
	for _, selected := range documents.documents {
		for _, alias := range selected.aliases {
			if _, present := before.documents[alias]; !present {
				return fmt.Errorf("%w: expected document was not observed", ErrInvocationOutsideChanged)
			}
			if _, present := after.documents[alias]; !present {
				return fmt.Errorf("%w: expected document was not observed", ErrInvocationOutsideChanged)
			}
		}
	}
	for _, key := range documents.keys {
		for _, observed := range []InvocationBaseline{before, after} {
			document, selected := observed.documents[key.document]
			if !selected {
				return fmt.Errorf("%w: document %q was not observed", ErrInvocationKeyChanged, key.document.AggregateRoot())
			}
			value, present, err := document.Lookup(key.path)
			if err != nil || !present || !value.Equal(key.value) {
				return errors.Join(fmt.Errorf("%w: %s at %q", ErrInvocationKeyChanged, key.path.String(), key.document.AggregateRoot()), err)
			}
		}
	}
	addresses := make([]aggregate.DocumentAddress, 0, len(before.documents))
	for address := range before.documents {
		addresses = append(addresses, address)
	}
	slices.SortFunc(addresses, func(left, right aggregate.DocumentAddress) int {
		return strings.Compare(string(left.Target())+"\x00"+string(left.Scope())+"\x00"+left.AggregateRoot().String(), string(right.Target())+"\x00"+string(right.Scope())+"\x00"+right.AggregateRoot().String())
	})
	if len(before.documents) != len(after.documents) {
		return fmt.Errorf("%w: observed document membership changed", ErrInvocationOutsideChanged)
	}
	for _, address := range addresses {
		current, present := after.documents[address]
		if !present {
			return fmt.Errorf("%w: document %q was not observed", ErrInvocationOutsideChanged, address.AggregateRoot())
		}
		same, err := rewrites.PreservesOutside(ctx, address, before.documents[address], current)
		if err != nil || !same {
			return errors.Join(fmt.Errorf("%w: %q", ErrInvocationOutsideChanged, address.AggregateRoot()), err)
		}
	}
	return nil
}
