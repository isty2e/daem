package fileset

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/isty2e/daem/internal/contractversion"
	"github.com/isty2e/daem/internal/effect/mutation"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	storagecommit "github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/encoding/jsonstrict"
)

const (
	transactionDirName      = "metadata-transaction"
	transactionMarkerFile   = "transaction.json"
	maximumMarkerBytes      = 1 << 20
	maximumMarkerJSONDepth  = 64
	transactionEvidenceMode = os.FileMode(0o600)
)

// Evidence images can also be missing; only the marker read establishes absence.
var errFileSetMarkerAbsent = errors.New("file-set transaction marker is absent")

type fileState struct {
	Exists     bool   `json:"exists"`
	Hash       string `json:"hash,omitempty"`
	BackupPath string `json:"backup_path,omitempty"`
	Mode       uint32 `json:"mode,omitempty"`
}

type targetMarker struct {
	Path        string    `json:"path"`
	Before      fileState `json:"before"`
	AfterHash   string    `json:"after_hash,omitempty"`
	Write       bool      `json:"write"`
	CommitPoint bool      `json:"commit_point,omitempty"`
}

type transactionMarker struct {
	Version   int                      `json:"version"`
	Targets   []targetMarker           `json:"targets"`
	Reference *referenceEvidenceMarker `json:"reference,omitempty"`
}

type referenceEvidenceMarker struct {
	Target     string                    `json:"target"`
	AfterImage referenceAfterImageMarker `json:"after_image"`
}

type referenceAfterImageMarker struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

func prepareMarker(ctx context.Context, stateDir string, targets []FileTarget) (transactionMarker, error) {
	return prepareMarkerVersion(ctx, stateDir, targets, contractversion.MetadataTransaction, false)
}

func prepareMarkerVersion(
	ctx context.Context,
	stateDir string,
	targets []FileTarget,
	version int,
	retainReference bool,
) (transactionMarker, error) {
	return prepareMarkerIntentVersion(ctx, stateDir, targets, version, retainReference, nil)
}

func prepareMarkerIntentVersion(
	ctx context.Context,
	stateDir string,
	targets []FileTarget,
	version int,
	retainReference bool,
	expected map[string]RecoveryTarget,
) (transactionMarker, error) {
	if err := ctx.Err(); err != nil {
		return transactionMarker{}, err
	}
	if err := admitFileSetTargetCount(len(targets)); err != nil {
		return transactionMarker{}, err
	}
	canonical, err := canonicalStateDir(stateDir)
	if err != nil {
		return transactionMarker{}, err
	}
	stateDir = canonical
	transactionDir := transactionDir(stateDir)
	if _, err := os.Lstat(transactionDir); err == nil {
		return transactionMarker{}, fmt.Errorf("file-set transaction evidence already exists at %s", transactionDir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return transactionMarker{}, fmt.Errorf("inspect file-set transaction evidence: %w", err)
	}
	if err := rejectAbandonedFileSetResidue(ctx, stateDir); err != nil {
		return transactionMarker{}, err
	}
	marker := transactionMarker{
		Version: version,
		Targets: make([]targetMarker, 0, len(targets)),
	}
	var referenceTarget *FileTarget
	if retainReference {
		for index := range targets {
			if targets[index].commitPoint {
				if referenceTarget != nil {
					return transactionMarker{}, fmt.Errorf("reference evidence requires exactly one commit-point target")
				}
				referenceTarget = &targets[index]
			}
		}
		if referenceTarget == nil || version != contractversion.MetadataTransactionReference {
			return transactionMarker{}, fmt.Errorf("reference evidence requires one generation-4 commit-point target")
		}
		marker.Reference = &referenceEvidenceMarker{
			Target: referenceTarget.path,
			AfterImage: referenceAfterImageMarker{
				Path:   referenceAfterImageName,
				Size:   int64(len(referenceTarget.content)),
				Digest: hashBytes(referenceTarget.content),
			},
		}
	}
	if version == contractversion.MetadataTransactionReference {
		referenceSize := int64(0)
		if marker.Reference != nil {
			referenceSize = marker.Reference.AfterImage.Size
		}
		if err := preflightStagedEvidenceSizes(ctx, targets, referenceSize); err != nil {
			return transactionMarker{}, err
		}
	}
	if err := storagecommit.PrepareCommitParent(ctx, transactionDir); err != nil {
		return transactionMarker{}, fmt.Errorf("prepare file-set evidence parent: %w", err)
	}

	capturedRoot, destination, err := rootedpath.CaptureDestinationNoFollow(transactionDir)
	if err != nil {
		return transactionMarker{}, fmt.Errorf("capture file-set evidence destination: %w", err)
	}
	defer func() { _ = capturedRoot.Close() }()
	capability, err := capturedRoot.Acquire(destination)
	if err != nil {
		return transactionMarker{}, fmt.Errorf("acquire file-set evidence publication capability: %w", err)
	}
	prepared, err := storagecommit.PrepareRootedTree(ctx, capability, func(writer mutationfs.RootedTreeWriter) error {
		var stagedEvidenceBytes int64
		if marker.Reference != nil {
			if err := admitMarkerEvidenceBytes(version, stagedEvidenceBytes, int(marker.Reference.AfterImage.Size)); err != nil {
				return fmt.Errorf("file-set reference evidence: %w", err)
			}
			stagedEvidenceBytes += marker.Reference.AfterImage.Size
		}
		for index, target := range targets {
			if err := ctx.Err(); err != nil {
				return err
			}
			backupName := fmt.Sprintf("target-%03d.before", index)
			before, content, captureErr := captureFileState(
				ctx,
				target.path,
				filepath.Join(transactionDir, backupName),
			)
			if captureErr != nil {
				return captureErr
			}
			row := targetMarker{
				Path:        target.path,
				Before:      before,
				Write:       target.write,
				CommitPoint: target.commitPoint,
			}
			if target.write {
				row.AfterHash = hashBytes(target.content)
			}
			marker.Targets = append(marker.Targets, row)
			if !before.Exists {
				continue
			}
			if err := admitMarkerEvidenceBytes(version, stagedEvidenceBytes, len(content)); err != nil {
				return err
			}
			path, pathErr := mutationfs.NewTreeRelativePath(backupName)
			if pathErr != nil {
				return pathErr
			}
			if writeErr := writer.WriteFile(path, transactionEvidenceMode, bytes.NewReader(content)); writeErr != nil {
				return writeErr
			}
			stagedEvidenceBytes += int64(len(content))
			content = nil
		}
		if marker.Reference != nil {
			referencePath, pathErr := mutationfs.NewTreeRelativePath(marker.Reference.AfterImage.Path)
			if pathErr != nil {
				return pathErr
			}
			if writeErr := writer.WriteFile(
				referencePath,
				transactionEvidenceMode,
				bytes.NewReader(referenceTarget.content),
			); writeErr != nil {
				return writeErr
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if expected != nil {
			if err := matchFileSetIntent(marker, expected); err != nil {
				return err
			}
		}
		markerContent, marshalErr := marshalMarker(marker)
		if marshalErr != nil {
			return fmt.Errorf("marshal file-set transaction marker: %w", marshalErr)
		}
		relativeMarker, pathErr := mutationfs.NewTreeRelativePath(transactionMarkerFile)
		if pathErr != nil {
			return pathErr
		}
		return writer.WriteFile(relativeMarker, transactionEvidenceMode, bytes.NewReader(markerContent))
	})
	if err != nil {
		return transactionMarker{}, fmt.Errorf("prepare file-set transaction evidence: %w", err)
	}
	if err := prepared.Commit(ctx); err != nil {
		return transactionMarker{}, fmt.Errorf("publish file-set transaction evidence: %w", err)
	}
	return marker, nil
}

func preflightStagedEvidenceSizes(ctx context.Context, targets []FileTarget, afterImageSize int64) error {
	if afterImageSize < 0 || afterImageSize > maximumTargetBytes {
		return fmt.Errorf("file-set reference after-image size exceeds the target limit")
	}
	stagedBytes := afterImageSize
	if err := admitStagedEvidenceBytes(0, int(afterImageSize), "file-set transaction evidence"); err != nil {
		return err
	}
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := os.Lstat(target.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect target before-image %q: %w", target.path, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("target before-image %q is not a regular file", target.path)
		}
		size := info.Size()
		if size < 0 || size > maximumTargetBytes {
			return fmt.Errorf("target before-image %q contains %d bytes, maximum %d", target.path, size, maximumTargetBytes)
		}
		if err := admitStagedEvidenceBytes(stagedBytes, int(size), "file-set transaction evidence"); err != nil {
			return err
		}
		stagedBytes += size
	}
	return nil
}

func admitMarkerEvidenceBytes(version int, total int64, additional int) error {
	if version == contractversion.MetadataTransaction {
		return admitStagedBeforeImageBytes(total, additional)
	}
	return admitStagedEvidenceBytes(total, additional, "file-set transaction evidence")
}

func marshalMarker(marker transactionMarker) ([]byte, error) {
	content, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return nil, err
	}
	content = append(content, '\n')
	if int64(len(content)) > maximumMarkerBytes {
		return nil, fmt.Errorf(
			"file-set transaction marker contains %d bytes, maximum %d",
			len(content),
			maximumMarkerBytes,
		)
	}
	return content, nil
}

func loadPendingMarker(ctx context.Context, stateDir string) (transactionMarker, error) {
	if err := observeCommitCleanupFence(ctx, stateDir, mutationfs.MaximumPhysicalPathDepth, &fenceObservationBudget{}); err != nil {
		return transactionMarker{}, err
	}
	return loadMarker(ctx, markerPath(stateDir))
}

func loadMarker(ctx context.Context, path string) (transactionMarker, error) {
	canonicalPath, err := mutation.CanonicalDirectoryEntryPath(path)
	if err != nil {
		return transactionMarker{}, fmt.Errorf("canonicalize file-set transaction marker path: %w", err)
	}
	return loadMarkerAtCanonicalPath(ctx, canonicalPath)
}

func loadMarkerAtCanonicalPath(ctx context.Context, canonicalPath string) (transactionMarker, error) {
	marker, _, err := loadMarkerAtCanonicalPathVersion(ctx, canonicalPath, contractversion.MetadataTransaction)
	return marker, err
}

func loadMarker4(ctx context.Context, path string) (transactionMarker, []byte, *reconstructedReferenceEvidence, error) {
	maximumPhysicalDepth := mutationfs.MaximumPhysicalPathDepth
	physicalWorkBudget := &fenceObservationBudget{}
	canonicalPath, err := mutation.CanonicalDirectoryEntryPathBounded(
		path,
		maximumPhysicalDepth,
		physicalWorkBudget,
	)
	if err != nil {
		return transactionMarker{}, nil, nil, fmt.Errorf("canonicalize file-set transaction marker path: %w", err)
	}
	return loadMarker4WithBudget(ctx, canonicalPath, maximumPhysicalDepth, physicalWorkBudget)
}

func loadMarker4WithBudget(
	ctx context.Context,
	canonicalPath string,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
) (transactionMarker, []byte, *reconstructedReferenceEvidence, error) {
	if maximumPhysicalDepth <= 0 || physicalWorkBudget == nil {
		return transactionMarker{}, nil, nil, fmt.Errorf("generation-4 file-set marker requires a path depth and shared work budget")
	}
	if err := admitFileSetFenceObservation(
		canonicalPath,
		maximumPhysicalDepth,
		physicalWorkBudget,
		1,
		maximumMarkerBytes,
	); err != nil {
		return transactionMarker{}, nil, nil, err
	}
	marker, content, err := loadMarkerAtCanonicalPathVersionWithBudget(
		ctx,
		canonicalPath,
		contractversion.MetadataTransactionReference,
		maximumPhysicalDepth,
		physicalWorkBudget,
	)
	if err != nil {
		return transactionMarker{}, nil, nil, err
	}
	evidence, err := reconstructReferenceEvidenceWithBudget(
		ctx,
		canonicalPath,
		marker,
		maximumPhysicalDepth,
		physicalWorkBudget,
	)
	if err != nil {
		return transactionMarker{}, nil, nil, err
	}
	return marker, content, evidence, nil
}

func loadMarkerAtCanonicalPathVersion(
	ctx context.Context,
	canonicalPath string,
	expectedVersion int,
) (transactionMarker, []byte, error) {
	return loadMarkerAtCanonicalPathVersionWithBudget(ctx, canonicalPath, expectedVersion, 0, nil)
}

func loadMarkerAtCanonicalPathVersionWithBudget(
	ctx context.Context,
	canonicalPath string,
	expectedVersion int,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
) (transactionMarker, []byte, error) {
	content, err := readMarkerContent(ctx, canonicalPath)
	if err != nil {
		return transactionMarker{}, nil, err
	}
	marker, err := decodeMarkerVersion(canonicalPath, content, expectedVersion, maximumPhysicalDepth, physicalWorkBudget)
	if err != nil {
		return transactionMarker{}, nil, err
	}
	return marker, content, nil
}

func decodeMarkerVersion(path string, content []byte, version, depth int, budget PhysicalWorkBudget) (transactionMarker, error) {
	envelope, err := jsonstrict.DecodeVersionEnvelope(
		content,
		"file-set transaction marker",
		maximumMarkerJSONDepth,
		version,
	)
	if err != nil {
		return transactionMarker{}, fmt.Errorf("parse file-set transaction marker %q: %w", path, err)
	}
	if err := markerVersionError(envelope); err != nil {
		return transactionMarker{}, err
	}
	return decodeValidatedMarkerContent(path, content, version, depth, budget)
}

func readMarkerContent(ctx context.Context, canonicalPath string) ([]byte, error) {
	snapshot, err := storagecommit.ReadRegularFileSnapshotUpTo(ctx, canonicalPath, maximumMarkerBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %w", errFileSetMarkerAbsent, err)
		}
		return nil, err
	}
	return snapshot.Content(), nil
}

func markerVersionError(envelope jsonstrict.VersionEnvelope) error {
	switch envelope.Disposition {
	case jsonstrict.VersionLegacy:
		return fmt.Errorf(
			"unsupported legacy file-set transaction marker version %d; use the daem version that wrote it to recover before upgrading and do not delete the transaction evidence",
			envelope.Version,
		)
	case jsonstrict.VersionFuture:
		return fmt.Errorf(
			"unsupported file-set transaction marker version %d; it was written by a newer daem, so upgrade daem before recovery and do not delete the transaction evidence",
			envelope.Version,
		)
	}
	return nil
}

func decodeValidatedMarkerContent(
	canonicalPath string,
	content []byte,
	expectedVersion int,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
) (transactionMarker, error) {
	if err := validateMarkerPresence(content, expectedVersion); err != nil {
		return transactionMarker{}, fmt.Errorf("parse file-set transaction marker %q: %w", canonicalPath, err)
	}
	var marker transactionMarker
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&marker); err != nil {
		return transactionMarker{}, fmt.Errorf("parse file-set transaction marker %q: %w", canonicalPath, err)
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err == nil {
		return transactionMarker{}, fmt.Errorf("file-set transaction marker %q contains multiple JSON values", canonicalPath)
	} else if err != io.EOF {
		return transactionMarker{}, fmt.Errorf("parse file-set transaction marker %q: %w", canonicalPath, err)
	}
	if expectedVersion == contractversion.MetadataTransactionReference {
		if maximumPhysicalDepth <= 0 || physicalWorkBudget == nil {
			return transactionMarker{}, fmt.Errorf("generation-4 file-set marker requires a path depth and shared work budget")
		}
		if err := validateMarkerForVersionWithBudget(
			canonicalPath,
			marker,
			expectedVersion,
			maximumPhysicalDepth,
			physicalWorkBudget,
		); err != nil {
			return transactionMarker{}, err
		}
	} else if err := validateMarkerForVersion(canonicalPath, marker, expectedVersion); err != nil {
		return transactionMarker{}, err
	}
	return marker, nil
}

func validateMarkerPresence(content []byte, version int) error {
	// Inspect raw fields before typed decoding can turn omitted or null
	// authority into zero-value before-image evidence.
	var root map[string]json.RawMessage
	if err := json.Unmarshal(content, &root); err != nil {
		return fmt.Errorf("decode marker fields: %w", err)
	}
	if _, err := requireMarkerField(root, "version", "file-set transaction marker"); err != nil {
		return err
	}
	targets, err := requireMarkerField(root, "targets", "file-set transaction marker")
	if err != nil {
		return err
	}
	if version == contractversion.MetadataTransaction {
		if _, exists := root["reference"]; exists {
			return fmt.Errorf("json: unknown field %q", "reference")
		}
	} else {
		if err := rejectMarkerNull(root, "reference", "file-set transaction marker"); err != nil {
			return err
		}
		if reference, exists := root["reference"]; exists {
			if err := validateReferencePresence(reference); err != nil {
				return err
			}
		}
	}
	var targetValues []json.RawMessage
	if err := json.Unmarshal(targets, &targetValues); err != nil {
		return fmt.Errorf("file-set transaction marker field %q must be an array: %w", "targets", err)
	}
	for index, targetValue := range targetValues {
		var target map[string]json.RawMessage
		if err := json.Unmarshal(targetValue, &target); err != nil {
			return fmt.Errorf("targets[%d] must be an object: %w", index, err)
		}
		prefix := fmt.Sprintf("targets[%d]", index)
		if _, err := requireMarkerField(target, "path", prefix); err != nil {
			return err
		}
		if err := rejectMarkerNull(target, "after_hash", prefix); err != nil {
			return err
		}
		if err := rejectMarkerNull(target, "commit_point", prefix); err != nil {
			return err
		}
		before, err := requireMarkerField(target, "before", prefix)
		if err != nil {
			return err
		}
		write, err := requireMarkerField(target, "write", prefix)
		if err != nil {
			return err
		}
		var writeValue bool
		if err := json.Unmarshal(write, &writeValue); err != nil {
			return fmt.Errorf("%s field %q must be a boolean: %w", prefix, "write", err)
		}
		if writeValue {
			if _, err := requireMarkerField(target, "after_hash", prefix); err != nil {
				return err
			}
		}
		if err := validateBeforePresence(before, prefix+".before"); err != nil {
			return err
		}
	}
	return nil
}

func validateReferencePresence(content json.RawMessage) error {
	var reference map[string]json.RawMessage
	if err := json.Unmarshal(content, &reference); err != nil {
		return fmt.Errorf("reference must be an object: %w", err)
	}
	if _, err := requireMarkerField(reference, "target", "reference"); err != nil {
		return err
	}
	afterImage, err := requireMarkerField(reference, "after_image", "reference")
	if err != nil {
		return err
	}
	var image map[string]json.RawMessage
	if err := json.Unmarshal(afterImage, &image); err != nil {
		return fmt.Errorf("reference field %q must be an object: %w", "after_image", err)
	}
	for _, field := range []string{"path", "size", "digest"} {
		if _, err := requireMarkerField(image, field, "reference.after_image"); err != nil {
			return err
		}
	}
	return nil
}

func validateBeforePresence(content json.RawMessage, name string) error {
	var state map[string]json.RawMessage
	if err := json.Unmarshal(content, &state); err != nil {
		return fmt.Errorf("%s must be an object: %w", name, err)
	}
	exists, err := requireMarkerField(state, "exists", name)
	if err != nil {
		return err
	}
	var existsValue bool
	if err := json.Unmarshal(exists, &existsValue); err != nil {
		return fmt.Errorf("%s field %q must be a boolean: %w", name, "exists", err)
	}
	for _, field := range []string{"hash", "backup_path", "mode"} {
		if err := rejectMarkerNull(state, field, name); err != nil {
			return err
		}
	}
	if !existsValue {
		return nil
	}
	for _, field := range []string{"hash", "backup_path", "mode"} {
		if _, err := requireMarkerField(state, field, name); err != nil {
			return err
		}
	}
	return nil
}

func requireMarkerField(fields map[string]json.RawMessage, field string, object string) (json.RawMessage, error) {
	value, ok := fields[field]
	if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return nil, fmt.Errorf("%s field %q is required and must not be null", object, field)
	}
	return value, nil
}

func rejectMarkerNull(fields map[string]json.RawMessage, field string, object string) error {
	value, ok := fields[field]
	if ok && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return fmt.Errorf("%s field %q must not be null", object, field)
	}
	return nil
}

func validateMarkerForVersion(path string, marker transactionMarker, version int) error {
	if version == contractversion.MetadataTransactionReference {
		return fmt.Errorf("generation-4 file-set marker validation requires a path depth and shared work budget")
	}
	return validateMarkerForVersionWithBudget(path, marker, version, 0, nil)
}

func validateMarkerForVersionWithBudget(
	path string,
	marker transactionMarker,
	version int,
	maximumPhysicalDepth int,
	physicalWorkBudget PhysicalWorkBudget,
) error {
	if marker.Version != version {
		return fmt.Errorf("unsupported file-set transaction marker version %d", marker.Version)
	}
	if version == contractversion.MetadataTransactionReference &&
		(maximumPhysicalDepth <= 0 || physicalWorkBudget == nil) {
		return fmt.Errorf("generation-4 file-set marker validation requires a path depth and shared work budget")
	}
	if version == contractversion.MetadataTransaction && marker.Reference != nil {
		return fmt.Errorf("unsupported file-set transaction marker reference field")
	}
	if len(marker.Targets) == 0 {
		return fmt.Errorf("file-set transaction marker requires targets")
	}
	if err := admitFileSetTargetCount(len(marker.Targets)); err != nil {
		return err
	}
	markerDir := filepath.Dir(path)
	previousOrdinary := ""
	commitPointSeen := false
	commitPointTarget := ""
	seenPaths := make(map[string]struct{}, len(marker.Targets))
	for index, target := range marker.Targets {
		if target.Path == "" || !filepath.IsAbs(target.Path) || filepath.Clean(target.Path) != target.Path {
			return fmt.Errorf("file-set transaction marker target[%d] has invalid path %q", index, target.Path)
		}
		if version == contractversion.MetadataTransactionReference {
			if err := rootedpath.ChargeAbsolutePath(target.Path, maximumPhysicalDepth, physicalWorkBudget); err != nil {
				return fmt.Errorf("file-set transaction marker target[%d] path depth or work is invalid: %w", index, err)
			}
		}
		if _, exists := seenPaths[target.Path]; exists {
			return fmt.Errorf("file-set transaction marker targets must be unique and canonically ordered")
		}
		seenPaths[target.Path] = struct{}{}
		if target.CommitPoint {
			if commitPointSeen {
				return fmt.Errorf("file-set transaction marker permits at most one commit point")
			}
			if !target.Write {
				return fmt.Errorf("file-set transaction marker commit point must write an after-image")
			}
			commitPointSeen = true
			commitPointTarget = target.Path
		} else {
			if commitPointSeen ||
				(previousOrdinary != "" && target.Path <= previousOrdinary) {
				return fmt.Errorf("file-set transaction marker targets must be unique and canonically ordered")
			}
			previousOrdinary = target.Path
		}
		if target.Write {
			if !isHash(target.AfterHash) {
				return fmt.Errorf("file-set transaction marker target[%d] has invalid after hash", index)
			}
		} else if target.AfterHash != "" {
			return fmt.Errorf("file-set transaction marker retained target[%d] must not have an after hash", index)
		}
		expectedBackup := filepath.Join(markerDir, fmt.Sprintf("target-%03d.before", index))
		if err := validateBeforeState(fmt.Sprintf("targets[%d].before", index), target.Before, expectedBackup); err != nil {
			return err
		}
	}
	if version == contractversion.MetadataTransactionReference && marker.Reference != nil {
		if err := validateReferenceMarker(marker, commitPointTarget); err != nil {
			return err
		}
	}
	return nil
}

func validateReferenceMarker(marker transactionMarker, commitPointTarget string) error {
	reference := marker.Reference
	if reference.Target == "" || !filepath.IsAbs(reference.Target) || filepath.Clean(reference.Target) != reference.Target {
		return fmt.Errorf("file-set transaction marker reference target has invalid path %q", reference.Target)
	}
	if commitPointTarget == "" || reference.Target != commitPointTarget {
		return fmt.Errorf("file-set reference target must match the validated commit-point target")
	}
	if reference.AfterImage.Path != referenceAfterImageName {
		return fmt.Errorf("file-set transaction marker reference after-image path must be the engine-owned artifact")
	}
	if reference.AfterImage.Size < 0 || reference.AfterImage.Size > maximumTargetBytes {
		return fmt.Errorf(
			"file-set reference after-image contains %d bytes, maximum %d",
			reference.AfterImage.Size,
			maximumTargetBytes,
		)
	}
	if !isHash(reference.AfterImage.Digest) {
		return fmt.Errorf("file-set transaction marker reference after-image has invalid digest")
	}
	for _, target := range marker.Targets {
		if target.Path != reference.Target {
			continue
		}
		if !target.Write || !target.CommitPoint {
			return fmt.Errorf("file-set reference target must be the write commit-point target")
		}
		if target.AfterHash != reference.AfterImage.Digest {
			return fmt.Errorf("file-set reference after-image digest does not match target after hash")
		}
		return nil
	}
	return fmt.Errorf("file-set reference target is not present in the transaction target set")
}

func validateBeforeState(name string, state fileState, expectedBackupPath string) error {
	if !state.Exists {
		if state.Hash != "" || state.BackupPath != "" || state.Mode != 0 {
			return fmt.Errorf("%s absent state must not retain file metadata", name)
		}
		return nil
	}
	if !isHash(state.Hash) {
		return fmt.Errorf("%s has invalid content hash", name)
	}
	if state.BackupPath != expectedBackupPath {
		return fmt.Errorf("%s backup path %q does not match transaction evidence", name, state.BackupPath)
	}
	if state.Mode == 0 || os.FileMode(state.Mode).Perm() != os.FileMode(state.Mode) {
		return fmt.Errorf("%s has invalid file mode", name)
	}
	return nil
}

func captureFileState(ctx context.Context, path string, activeBackupPath string) (fileState, []byte, error) {
	content, mode, err := readTransactionFile(ctx, path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fileState{}, nil, nil
		}
		return fileState{}, nil, fmt.Errorf("capture before-image %q: %w", path, err)
	}
	return fileState{
		Exists:     true,
		Hash:       hashBytes(content),
		BackupPath: activeBackupPath,
		Mode:       uint32(mode.Perm()),
	}, content, nil
}

func canonicalStateDir(path string) (string, error) {
	return canonicalStateDirWithPathResolver(path, mutation.CanonicalDirectoryEntryPath, nil)
}

func canonicalStateDirBounded(
	path string,
	maximumPhysicalDepth int,
	budget rootedpath.PhysicalTraversalBudget,
) (string, error) {
	return canonicalStateDirWithPathResolver(
		path,
		func(probe string) (string, error) {
			return mutation.CanonicalDirectoryEntryPathBounded(probe, maximumPhysicalDepth, budget)
		},
		func(clean string) error {
			return rootedpath.ChargeAbsolutePath(clean, maximumPhysicalDepth, budget)
		},
	)
}

func canonicalStateDirWithPathResolver(
	path string,
	resolveProbe func(string) (string, error),
	chargeLstat func(string) error,
) (string, error) {
	if path == "" {
		return "", fmt.Errorf("file-set transaction state dir is required")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", wrapFileSetAccessUnprovable(
			fmt.Errorf("resolve file-set transaction state dir %q: %w", path, err),
		)
	}
	clean := filepath.Clean(absolute)
	if chargeLstat != nil {
		if err := chargeLstat(clean); err != nil {
			return "", wrapFileSetAccessUnprovable(
				fmt.Errorf("admit file-set transaction state dir %q: %w", path, err),
			)
		}
	}
	info, lstatErr := os.Lstat(clean)
	switch {
	case lstatErr == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0):
		return "", wrapFileSetAccessUnprovable(fmt.Errorf(
			"file-set transaction state dir %q is not a directory",
			path,
		))
	case lstatErr != nil && !errors.Is(lstatErr, os.ErrNotExist):
		return "", wrapFileSetAccessUnprovable(fmt.Errorf(
			"inspect file-set transaction state dir %q: %w",
			path,
			lstatErr,
		))
	}
	probe, err := resolveProbe(filepath.Join(clean, ".metadata-state-probe"))
	if err != nil {
		return "", wrapFileSetAccessUnprovable(
			fmt.Errorf("canonicalize file-set transaction state dir %q: %w", path, err),
		)
	}
	return filepath.Dir(probe), nil
}

func transactionDir(stateDir string) string {
	return filepath.Join(stateDir, transactionDirName)
}

func markerPath(stateDir string) string {
	return filepath.Join(transactionDir(stateDir), transactionMarkerFile)
}

func hashBytes(content []byte) string {
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func isHash(value string) bool {
	if !strings.HasPrefix(value, "sha256:") {
		return false
	}
	decoded, err := hex.DecodeString(strings.TrimPrefix(value, "sha256:"))
	return err == nil && len(decoded) == sha256.Size
}
