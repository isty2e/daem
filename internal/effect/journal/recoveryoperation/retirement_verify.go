package recoveryoperation

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"strconv"

	"github.com/isty2e/daem/internal/assurance/durable"
	journalinventory "github.com/isty2e/daem/internal/effect/journal/inventory"

	journalrecord "github.com/isty2e/daem/internal/effect/journal/record"
	"github.com/isty2e/daem/internal/effect/journal/retirement"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/effect/workmeasure"
)

type retirementTreeEvidence struct {
	identity          mutationfs.EntryIdentity
	work              workmeasure.ArtifactWork
	fingerprint       string
	stableFingerprint string
	fileSizes         map[string]int64
	fileFingerprints  map[string]string
	selectedModes     map[string]fs.FileMode
}

func (evidence retirementTreeEvidence) valid() bool {
	return evidence.identity != nil &&
		evidence.identity.Kind() == mutationfs.EntryKindDirectory &&
		evidence.fingerprint != ""
}

func (evidence retirementTreeEvidence) sameTree(other retirementTreeEvidence) bool {
	return evidence.valid() && other.valid() &&
		evidence.work.Equal(other.work) &&
		evidence.fingerprint == other.fingerprint
}

func (evidence retirementTreeEvidence) sameTreeExceptMutableFile(
	other retirementTreeEvidence,
) bool {
	return evidence.valid() && other.valid() &&
		evidence.stableFingerprint != "" &&
		evidence.stableFingerprint == other.stableFingerprint
}

func (evidence retirementTreeEvidence) fileFingerprint(path string) string {
	if evidence.fileFingerprints == nil {
		return ""
	}
	return evidence.fileFingerprints[path]
}

type retirementTreeSnapshotSink struct {
	hasher           hash.Hash
	stableHasher     hash.Hash
	mutableFile      string
	entries          int
	bytes            int64
	fileSizes        map[string]int64
	fileFingerprints map[string]string
	selectedModes    map[string]fs.FileMode
	failure          error
}

func newRetirementTreeSnapshotSink() *retirementTreeSnapshotSink {
	return newRetirementTreeSnapshotSinkWithMutableFile("")
}

func newRetirementTreeSnapshotSinkWithMutableFile(
	mutableFile string,
) *retirementTreeSnapshotSink {
	return &retirementTreeSnapshotSink{
		hasher:           sha256.New(),
		stableHasher:     sha256.New(),
		mutableFile:      mutableFile,
		fileSizes:        make(map[string]int64),
		fileFingerprints: make(map[string]string),
	}
}

func (sink *retirementTreeSnapshotSink) VisitRoot(mode fs.FileMode) error {
	if sink.selectedModes != nil {
		sink.selectedModes["."] = mode.Perm()
	}
	return sink.writeStableRecord("root", strconv.FormatUint(uint64(mode.Perm()), 8))
}

func (sink *retirementTreeSnapshotSink) VisitDirectory(
	path mutationfs.TreeRelativePath,
	mode fs.FileMode,
) error {
	if sink.selectedModes != nil {
		sink.selectedModes[path.Path()] = mode.Perm()
	}
	sink.entries++
	return sink.writeStableRecord(
		"directory",
		path.Path(),
		strconv.FormatUint(uint64(mode.Perm()), 8),
	)
}

func (sink *retirementTreeSnapshotSink) VisitRegularFile(
	path mutationfs.TreeRelativePath,
	mode fs.FileMode,
	size int64,
	content io.Reader,
) error {
	sink.entries++
	sink.bytes += size
	if sink.selectedModes != nil {
		sink.selectedModes[path.Path()] = mode.Perm()
	}
	sink.fileSizes[path.Path()] = size
	fields := []string{
		"file",
		path.Path(),
		strconv.FormatUint(uint64(mode.Perm()), 8),
		strconv.FormatInt(size, 10),
	}
	if err := sink.writeRecord(sink.hasher, fields...); err != nil {
		return err
	}
	fileHasher := sha256.New()
	writers := []io.Writer{sink.hasher, fileHasher}
	if path.Path() == sink.mutableFile {
		if err := sink.writeRecord(
			sink.stableHasher,
			"mutable-file",
			path.Path(),
			strconv.FormatUint(uint64(mode.Perm()), 8),
		); err != nil {
			return err
		}
	} else {
		if err := sink.writeRecord(sink.stableHasher, fields...); err != nil {
			return err
		}
		writers = append(writers, sink.stableHasher)
	}
	_, err := io.Copy(io.MultiWriter(writers...), content)
	if err == nil {
		sink.fileFingerprints[path.Path()] = hex.EncodeToString(fileHasher.Sum(nil))
	}
	return err
}

func (sink *retirementTreeSnapshotSink) writeStableRecord(fields ...string) error {
	if err := sink.writeRecord(sink.hasher, fields...); err != nil {
		return err
	}
	return sink.writeRecord(sink.stableHasher, fields...)
}

func (sink *retirementTreeSnapshotSink) writeRecord(
	destination hash.Hash,
	fields ...string,
) error {
	if sink == nil || destination == nil {
		return fmt.Errorf("journal retirement tree sink is uninitialized")
	}
	for _, field := range fields {
		if err := binary.Write(destination, binary.BigEndian, uint64(len(field))); err != nil {
			sink.failure = errors.Join(sink.failure, err)
			return err
		}
		if _, err := io.WriteString(destination, field); err != nil {
			sink.failure = errors.Join(sink.failure, err)
			return err
		}
	}
	return nil
}

func (sink *retirementTreeSnapshotSink) evidence(
	identity mutationfs.EntryIdentity,
) (retirementTreeEvidence, error) {
	if sink == nil || sink.failure != nil {
		return retirementTreeEvidence{}, sink.failure
	}
	work, err := workmeasure.NewArtifactWork(sink.entries, sink.bytes)
	if err != nil {
		return retirementTreeEvidence{}, err
	}
	return retirementTreeEvidence{
		identity:          identity,
		work:              work,
		fingerprint:       hex.EncodeToString(sink.hasher.Sum(nil)),
		stableFingerprint: hex.EncodeToString(sink.stableHasher.Sum(nil)),
		fileSizes:         sink.fileSizes,
		fileFingerprints:  sink.fileFingerprints,
		selectedModes:     sink.selectedModes,
	}, nil
}

func requireJournalFingerprintWithDecoder(
	ctx context.Context,
	filesystem mutationfs.RootedStore,
	authority *rootedpath.EntryAuthority,
	expected string,
	stateCodec durable.SnapshotCodec,
	label string,
	decoder journalinventory.JournalDecoder,
	maxBytes int64,
) error {
	if authority == nil {
		return fmt.Errorf("%s record authority is required", label)
	}
	if expected == "" {
		return fmt.Errorf("%s fingerprint is required", label)
	}
	if stateCodec == nil {
		return fmt.Errorf("%s state codec is required", label)
	}
	if decoder == nil {
		decoder = journalrecord.DecodeOrdinarySnapshot
	}
	capability, err := authority.Acquire()
	if err != nil {
		return err
	}
	content, mode, identity, readErr := filesystem.ReadRootedRegularFileUpTo(ctx, capability, maxBytes)
	if readErr != nil {
		return errors.Join(readErr, capability.Close())
	}
	snapshot, err := mutationfs.NewRegularFileSnapshot(content, mode, identity)
	if err != nil {
		return errors.Join(err, capability.Close())
	}
	journal, err := decoder(ctx, snapshot, journalrecord.FileName, stateCodec)
	if err != nil {
		return errors.Join(err, capability.Close())
	}
	fingerprint, err := journal.AuthorityFingerprint(ctx, stateCodec)
	if err != nil {
		return errors.Join(err, capability.Close())
	}
	if fingerprint != expected {
		return errors.Join(fmt.Errorf("%s changed before visibility transition", label), capability.Close())
	}
	return capability.Close()
}

type retirementControlSnapshotSink struct {
	expected      retirement.Record
	controlName   string
	tree          *retirementTreeSnapshotSink
	rootSeen      bool
	rootMode      fs.FileMode
	children      []retirement.EntryEvidence
	recordContent []byte
	failure       error
}

func (sink *retirementControlSnapshotSink) VisitRoot(mode fs.FileMode) error {
	if err := sink.tree.VisitRoot(mode); err != nil {
		return err
	}
	sink.rootSeen = true
	sink.rootMode = mode.Perm()
	return nil
}

func (sink *retirementControlSnapshotSink) VisitDirectory(
	path mutationfs.TreeRelativePath,
	mode fs.FileMode,
) error {
	if err := sink.tree.VisitDirectory(path, mode); err != nil {
		return err
	}
	return fmt.Errorf(
		"journal retirement control contains unexpected directory %q with mode %04o",
		path.Path(),
		mode.Perm(),
	)
}

func (sink *retirementControlSnapshotSink) VisitRegularFile(
	path mutationfs.TreeRelativePath,
	mode fs.FileMode,
	size int64,
	content io.Reader,
) error {
	var payload bytes.Buffer
	teed := io.TeeReader(content, &payload)
	if err := sink.tree.VisitRegularFile(path, mode, size, teed); err != nil {
		return err
	}
	if size > retirement.MaximumRecordBytes {
		return fmt.Errorf(
			"journal retirement control file %q exceeds %d bytes",
			path.Path(),
			retirement.MaximumRecordBytes,
		)
	}
	evidence, err := retirement.NewEntryEvidence(
		path.Path(),
		retirement.EntryRegular,
		mode.Perm(),
		true,
		size,
	)
	if err != nil {
		sink.failure = errors.Join(sink.failure, err)
	}
	sink.children = append(sink.children, evidence)

	if path.Path() == retirement.RecordFileName {
		sink.recordContent = payload.Bytes()
	}
	return nil
}

func (sink *retirementControlSnapshotSink) validate() error {
	if sink.failure != nil {
		return sink.failure
	}
	if !sink.rootSeen {
		return fmt.Errorf("journal retirement control root is missing")
	}
	directory, err := retirement.NewEntryEvidence(
		sink.controlName,
		retirement.EntryDirectory,
		sink.rootMode,
		true,
		0,
	)
	if err != nil {
		return err
	}
	control, err := retirement.ValidateControl(retirement.ControlEvidence{
		Directory:     directory,
		Children:      sink.children,
		RecordContent: sink.recordContent,
	})
	if err != nil {
		return err
	}
	if !control.Record().Equal(sink.expected) {
		return fmt.Errorf("journal retirement record changed")
	}
	return nil
}

func observeRetirementControl(
	ctx context.Context,
	filesystem mutationfs.RootedStore,
	authority *rootedpath.EntryAuthority,
	expected retirement.Record,
	limits mutationfs.TreeTraversalLimits,
) (retirementTreeEvidence, error) {
	if authority == nil {
		return retirementTreeEvidence{}, fmt.Errorf("journal retirement control authority is required")
	}
	capability, err := authority.Acquire()
	if err != nil {
		return retirementTreeEvidence{}, err
	}
	sink := &retirementControlSnapshotSink{
		expected:    expected,
		controlName: expected.Identity().ControlName(),
		tree:        newRetirementTreeSnapshotSink(),
	}
	identity, snapshotErr := filesystem.SnapshotRootedDirectory(
		ctx,
		capability,
		limits,
		sink,
	)
	validationErr := sink.validate()
	evidence, evidenceErr := sink.tree.evidence(identity)
	closeErr := capability.Close()
	if snapshotErr != nil || validationErr != nil || evidenceErr != nil || closeErr != nil {
		return retirementTreeEvidence{}, errors.Join(
			snapshotErr,
			validationErr,
			evidenceErr,
			closeErr,
		)
	}
	return evidence, nil
}

func requireRetirementControl(
	ctx context.Context,
	filesystem mutationfs.RootedStore,
	authority *rootedpath.EntryAuthority,
	expected retirement.Record,
	limits mutationfs.TreeTraversalLimits,
) error {
	_, err := observeRetirementControl(ctx, filesystem, authority, expected, limits)
	return err
}

func readRetirementRecord(
	ctx context.Context,
	filesystem mutationfs.RootedStore,
	authority *rootedpath.EntryAuthority,
	expected retirement.Record,
) (
	rootedpath.CommitCapability,
	mutationfs.EntryIdentity,
	error,
) {
	if authority == nil {
		return nil, nil, fmt.Errorf("journal retirement record authority is required")
	}
	capability, err := authority.Acquire()
	if err != nil {
		return nil, nil, err
	}
	content, _, identity, err := filesystem.ReadRootedRegularFileUpTo(
		ctx,
		capability,
		retirement.MaximumRecordBytes,
	)
	if err != nil {
		return nil, nil, errors.Join(err, capability.Close())
	}
	observed, err := retirement.Decode(content)
	if err != nil {
		return nil, nil, errors.Join(err, capability.Close())
	}
	if !observed.Equal(expected) {
		return nil, nil, errors.Join(
			fmt.Errorf("journal retirement record changed"),
			capability.Close(),
		)
	}
	return capability, identity, nil
}

func observeRetirementPreparation(
	ctx context.Context,
	execution retirementExecution,
	bindings retirementBindings,
	budget *physicalwork.Budget,
	filesystem mutationfs.RootedStore,
) (retirementExecutionEvidence, error) {
	evidence := retirementExecutionEvidence{}
	var err error
	if execution.start == retirementStartActive {
		evidence.active, err = observeActiveRetirementDirectory(
			ctx,
			filesystem,
			bindings.active,
			budget,
			journalinventory.RecoveryTreeTraversalLimits().MaximumEntries(),
			journalinventory.RecoveryTreeTraversalLimits().MaximumDepth(),
			journalinventory.RecoveryTreeTraversalLimits().MaximumBytes(),
			execution.selectedPayloads != nil,
		)
		if err != nil {
			return retirementExecutionEvidence{}, fmt.Errorf("observe active recovery journal: %w", err)
		}
		if !execution.activeAuthority.Matches(evidence.active.identity) {
			return retirementExecutionEvidence{}, fmt.Errorf("active recovery journal identity changed before retirement preparation")
		}
		journalBytes := evidence.active.fileSizes[journalrecord.FileName]
		if journalBytes <= 0 || journalBytes > journalrecord.MaximumBytes {
			return retirementExecutionEvidence{}, fmt.Errorf("active recovery journal record has invalid size")
		}
		if !journalFingerprintMatchesEvidence(execution.journalFingerprint, evidence.active) {
			return retirementExecutionEvidence{}, fmt.Errorf("active recovery journal record differs from its retirement plan")
		}
		evidence.activeLimits, err = exactRetirementTreeLimits(
			evidence.active.work,
			journalinventory.RecoveryTreeTraversalLimits().MaximumDepth(),
		)
		if err != nil {
			return retirementExecutionEvidence{}, err
		}
		if execution.selectedPayloads != nil {
			if err := validateRetirementPayloads(evidence.active, execution.selectedPayloads); err != nil {
				return retirementExecutionEvidence{}, err
			}
			evidence.activeEnvelopeLimits = evidence.activeLimits
		} else {
			evidence.activeEnvelopeLimits, err = activeRetirementEnvelopeLimits(evidence.active)
			if err != nil {
				return retirementExecutionEvidence{}, err
			}
		}
	}

	evidence.control, evidence.controlPresent, err = observeOptionalRetirementControl(
		ctx,
		filesystem,
		bindings.control,
		execution.record,
		budget,
	)
	if err != nil {
		return retirementExecutionEvidence{}, err
	}
	if execution.start != retirementStartActive && !evidence.controlPresent {
		return retirementExecutionEvidence{}, fmt.Errorf("journal cleanup control disappeared before preparation")
	}

	wantResidue := execution.start == retirementStartPrepared ||
		execution.start == retirementStartFinalizingWithResidue
	evidence.residue, evidence.residuePresent, err = observeOptionalRetirementDirectory(
		ctx,
		filesystem,
		bindings.residue,
		budget,
	)
	if err != nil {
		return retirementExecutionEvidence{}, err
	}
	if evidence.residuePresent != wantResidue {
		if evidence.residuePresent {
			return retirementExecutionEvidence{}, fmt.Errorf("journal retirement residue appeared after cleanup planning")
		}
		return retirementExecutionEvidence{}, fmt.Errorf("journal retirement residue disappeared after cleanup planning")
	}
	if execution.start == retirementStartActive && evidence.residuePresent {
		return retirementExecutionEvidence{}, fmt.Errorf("journal retirement residue exists before active retirement")
	}
	if evidence.residuePresent {
		evidence.residueLimits, err = exactRetirementTreeLimits(
			evidence.residue.work,
			journalinventory.RecoveryTreeTraversalLimits().MaximumDepth(),
		)
		if err != nil {
			return retirementExecutionEvidence{}, err
		}
	}
	if err := requireRetirementEntryAbsent(ctx, filesystem, bindings.garbage, "journal retirement GC residue"); err != nil {
		return retirementExecutionEvidence{}, err
	}

	currentWork := evidence.control.work
	currentRecordBytes := int64(0)
	if evidence.controlPresent {
		currentRecordBytes = evidence.control.fileSizes[retirement.RecordFileName]
	} else {
		encoded, encodeErr := retirement.Encode(execution.record)
		if encodeErr != nil {
			return retirementExecutionEvidence{}, encodeErr
		}
		currentWork, err = workmeasure.NewArtifactWork(1, int64(len(encoded)))
		if err != nil {
			return retirementExecutionEvidence{}, err
		}
		currentRecordBytes = int64(len(encoded))
	}
	evidence.controlCurrentWork = currentWork
	evidence.controlCurrentLimits, err = exactRetirementTreeLimits(
		currentWork,
		journalinventory.RetirementControlTraversalLimits().MaximumDepth(),
	)
	if err != nil {
		return retirementExecutionEvidence{}, err
	}
	finalizing, err := execution.record.Finalizing()
	if err != nil {
		return retirementExecutionEvidence{}, err
	}
	finalContent, err := retirement.Encode(finalizing)
	if err != nil {
		return retirementExecutionEvidence{}, err
	}
	finalWork, err := workmeasure.NewArtifactWork(
		currentWork.Entries(),
		currentWork.Bytes()-currentRecordBytes+int64(len(finalContent)),
	)
	if err != nil {
		return retirementExecutionEvidence{}, err
	}
	evidence.controlFinalWork = finalWork
	evidence.controlFinalLimits, err = exactRetirementTreeLimits(
		finalWork,
		journalinventory.RetirementControlTraversalLimits().MaximumDepth(),
	)
	if err != nil {
		return retirementExecutionEvidence{}, err
	}
	return evidence, nil
}

func observeOptionalRetirementControl(
	ctx context.Context,
	filesystem mutationfs.RootedStore,
	authority *rootedpath.EntryAuthority,
	expected retirement.Record,
	budget *physicalwork.Budget,
) (retirementTreeEvidence, bool, error) {
	present, err := retirementEntryPresent(ctx, filesystem, authority)
	if err != nil || !present {
		return retirementTreeEvidence{}, present, err
	}
	limits, err := retirementPreparationLimits(
		budget,
		journalinventory.RetirementControlTraversalLimits().MaximumEntries(),
		journalinventory.RetirementControlTraversalLimits().MaximumDepth(),
		journalinventory.RetirementControlTraversalLimits().MaximumBytes(),
	)
	if err != nil {
		return retirementTreeEvidence{}, false, err
	}
	evidence, err := observeRetirementControl(ctx, filesystem, authority, expected, limits)
	if err != nil {
		return retirementTreeEvidence{}, false, err
	}
	if err := budget.AdmitRetirementDirectoryObservation(evidence.work); err != nil {
		return retirementTreeEvidence{}, false, err
	}
	return evidence, true, nil
}

func observeOptionalRetirementDirectory(
	ctx context.Context,
	filesystem mutationfs.RootedStore,
	authority *rootedpath.EntryAuthority,
	budget *physicalwork.Budget,
) (retirementTreeEvidence, bool, error) {
	present, err := retirementEntryPresent(ctx, filesystem, authority)
	if err != nil || !present {
		return retirementTreeEvidence{}, present, err
	}
	evidence, err := observeRetirementDirectory(
		ctx,
		filesystem,
		authority,
		budget,
		journalinventory.RecoveryTreeTraversalLimits().MaximumEntries(),
		journalinventory.RecoveryTreeTraversalLimits().MaximumDepth(),
		journalinventory.RecoveryTreeTraversalLimits().MaximumBytes(),
	)
	if err != nil {
		return retirementTreeEvidence{}, false, err
	}
	return evidence, true, nil
}

func observeRetirementDirectory(
	ctx context.Context,
	filesystem mutationfs.RootedStore,
	authority *rootedpath.EntryAuthority,
	budget *physicalwork.Budget,
	maximumEntries int,
	maximumDepth int,
	maximumBytes int64,
) (retirementTreeEvidence, error) {
	limits, err := retirementPreparationLimits(
		budget,
		maximumEntries,
		maximumDepth,
		maximumBytes,
	)
	if err != nil {
		return retirementTreeEvidence{}, err
	}
	evidence, err := observeRetirementDirectoryWithLimits(
		ctx,
		filesystem,
		authority,
		limits,
		newRetirementTreeSnapshotSink(),
	)
	if err != nil {
		return retirementTreeEvidence{}, err
	}
	if err := budget.AdmitRetirementDirectoryObservation(evidence.work); err != nil {
		return retirementTreeEvidence{}, err
	}
	return evidence, nil
}

func observeActiveRetirementDirectory(
	ctx context.Context,
	filesystem mutationfs.RootedStore,
	authority *rootedpath.EntryAuthority,
	budget *physicalwork.Budget,
	maximumEntries int,
	maximumDepth int,
	maximumBytes int64,
	selected bool,
) (retirementTreeEvidence, error) {
	limits, err := retirementPreparationLimits(
		budget,
		maximumEntries,
		maximumDepth,
		maximumBytes,
	)
	if err != nil {
		return retirementTreeEvidence{}, err
	}
	sink := newRetirementTreeSnapshotSinkWithMutableFile(journalrecord.FileName)
	if selected {
		sink.selectedModes = make(map[string]fs.FileMode)
	}
	evidence, err := observeRetirementDirectoryWithLimits(
		ctx,
		filesystem,
		authority,
		limits,
		sink,
	)
	if err != nil {
		return retirementTreeEvidence{}, err
	}
	if err := budget.AdmitRetirementDirectoryObservation(evidence.work); err != nil {
		return retirementTreeEvidence{}, err
	}
	return evidence, nil
}

func observeRetirementDirectoryWithLimits(
	ctx context.Context,
	filesystem mutationfs.RootedStore,
	authority *rootedpath.EntryAuthority,
	limits mutationfs.TreeTraversalLimits,
	sink *retirementTreeSnapshotSink,
) (retirementTreeEvidence, error) {
	capability, err := authority.Acquire()
	if err != nil {
		return retirementTreeEvidence{}, err
	}
	identity, snapshotErr := filesystem.SnapshotRootedDirectory(ctx, capability, limits, sink)
	evidence, evidenceErr := sink.evidence(identity)
	closeErr := capability.Close()
	if snapshotErr != nil || evidenceErr != nil || closeErr != nil {
		return retirementTreeEvidence{}, errors.Join(snapshotErr, evidenceErr, closeErr)
	}
	return evidence, nil
}

func retirementPreparationLimits(
	budget *physicalwork.Budget,
	maximumEntries int,
	maximumDepth int,
	maximumBytes int64,
) (mutationfs.TreeTraversalLimits, error) {
	if budget == nil || budget.RemainingEntries() < 1 {
		return mutationfs.TreeTraversalLimits{}, fmt.Errorf("journal retirement observation has no entry capacity")
	}
	return mutationfs.NewTreeTraversalLimits(
		min(maximumEntries, budget.RemainingEntries()-1),
		maximumDepth,
		min(maximumBytes, budget.RemainingBytes()),
	)
}

func exactRetirementTreeLimits(
	work workmeasure.ArtifactWork,
	maximumDepth int,
) (mutationfs.TreeTraversalLimits, error) {
	return mutationfs.NewTreeTraversalLimits(
		work.Entries(),
		maximumDepth,
		work.Bytes(),
	)
}

func activeRetirementEnvelopeLimits(
	evidence retirementTreeEvidence,
) (mutationfs.TreeTraversalLimits, error) {
	journalBytes := evidence.fileSizes[journalrecord.FileName]
	if journalBytes <= 0 || journalBytes > journalrecord.MaximumBytes {
		return mutationfs.TreeTraversalLimits{}, fmt.Errorf("active recovery journal record has invalid size")
	}
	maximumBytes := evidence.work.Bytes() - journalBytes + journalrecord.MaximumBytes
	work, err := workmeasure.NewArtifactWork(evidence.work.Entries(), maximumBytes)
	if err != nil {
		return mutationfs.TreeTraversalLimits{}, err
	}
	return exactRetirementTreeLimits(work, journalinventory.RecoveryTreeTraversalLimits().MaximumDepth())
}

// An immutable selected journal's initial retirement seal is also its complete
// payload integrity check. Later retirement checks compare that exact seal.
func validateRetirementPayloads(observed retirementTreeEvidence, record journalrecord.SelectedPayloadRecord) error {
	payloads := record.Payloads()
	entries := 1 + len(payloads)
	if len(payloads) > 0 {
		entries++
	}
	if len(observed.fileSizes) != 1+len(payloads) || observed.work.Entries() != entries {
		return fmt.Errorf("selected retirement tree does not match its image inventory")
	}
	if observed.selectedModes["."] != retirement.DirectoryMode || observed.selectedModes[journalrecord.FileName] != journalrecord.Mode || len(payloads) > 0 && observed.selectedModes[journalrecord.SkillBlobDirectory] != retirement.DirectoryMode {
		return fmt.Errorf("selected retirement journal metadata differs from its private layout")
	}
	for _, b := range payloads {
		name := journalrecord.SkillBlobDirectory + "/" + b.Name
		if observed.selectedModes[name] != journalrecord.Mode || observed.fileSizes[name] != b.Size || "sha256:"+observed.fileFingerprint(name) != b.Digest {
			return fmt.Errorf("selected retirement image %q differs from its record", b.Name)
		}
	}
	return nil
}

func journalFingerprintMatchesEvidence(
	fingerprint string,
	evidence retirementTreeEvidence,
) bool {
	return fingerprint != "" &&
		fingerprint == "sha256:"+evidence.fileFingerprint(journalrecord.FileName)
}

func retirementEntryPresent(
	ctx context.Context,
	filesystem mutationfs.RootedStore,
	authority *rootedpath.EntryAuthority,
) (bool, error) {
	capability, err := authority.Acquire()
	if err != nil {
		return false, err
	}
	_, observeErr := filesystem.CaptureRootedEntryIdentity(ctx, capability)
	closeErr := capability.Close()
	if errors.Is(observeErr, fs.ErrNotExist) {
		return false, closeErr
	}
	if observeErr != nil || closeErr != nil {
		return false, errors.Join(observeErr, closeErr)
	}
	return true, nil
}
