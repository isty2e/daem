//go:build darwin || linux

package commit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
	"golang.org/x/sys/unix"
)

const maximumSymlinkTargetBytes = 1 << 20

// ReadRegularFileSnapshotUpTo returns an identity-stable, no-follow snapshot
// while reading at most maximumBytes of payload. Zero admits only an empty file.
func ReadRegularFileSnapshotUpTo(
	ctx context.Context,
	path string,
	maximumBytes int64,
) (mutationfs.RegularFileSnapshot, error) {
	if maximumBytes < 0 {
		return mutationfs.RegularFileSnapshot{}, fmt.Errorf("regular file snapshot maximum bytes must not be negative")
	}
	content, mode, identity, err := readRegularFileSnapshotWithin(ctx, path, nil, &maximumBytes, faultPlan{}, false)
	if err != nil {
		return mutationfs.RegularFileSnapshot{}, err
	}
	return newRegularFileSnapshot(content, mode, identity)
}

// ReadRootedRegularFile returns content, mode, and identity from one rooted
// no-follow snapshot. It does not consume capability; the caller must pass the
// same capability to the following replacement or close it on every exit.
func ReadRootedRegularFile(
	ctx context.Context,
	capability rootedpath.CommitCapability,
) ([]byte, fs.FileMode, EntryIdentity, error) {
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return nil, 0, EntryIdentity{}, err
	}
	return readRegularFileSnapshotWithFaults(ctx, path, capability, 0, faultPlan{})
}

// ReadRootedRegularFileUpTo returns one rooted no-follow snapshot while
// reading at most maximumBytes of payload. Zero admits only an empty file.
// It does not consume capability.
func ReadRootedRegularFileUpTo(
	ctx context.Context,
	capability rootedpath.CommitCapability,
	maximumBytes int64,
) ([]byte, fs.FileMode, EntryIdentity, error) {
	if maximumBytes < 0 {
		return nil, 0, EntryIdentity{}, fmt.Errorf("rooted regular file maximum bytes must not be negative")
	}
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return nil, 0, EntryIdentity{}, err
	}
	return readRegularFileSnapshotWithin(ctx, path, capability, &maximumBytes, faultPlan{}, false)
}

// ReadRootedRegularFileWithWorkBudget charges one entry and its observed size
// before reading payload. Growth beyond that prepaid size refuses. The caller
// retains the capability on success and failure.
func ReadRootedRegularFileWithWorkBudget(ctx context.Context, capability rootedpath.CommitCapability, maximumBytes int64) ([]byte, fs.FileMode, EntryIdentity, error) {
	if maximumBytes < 0 {
		return nil, 0, EntryIdentity{}, fmt.Errorf("rooted regular file maximum bytes must not be negative")
	}
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return nil, 0, EntryIdentity{}, err
	}
	return readRegularFileSnapshotWithin(ctx, path, capability, &maximumBytes, faultPlan{}, true)
}

// ReadRootedSymlinkTarget returns one identity-stable, no-follow symbolic-link
// target without consuming the supplied capability.
func ReadRootedSymlinkTarget(
	ctx context.Context,
	capability rootedpath.CommitCapability,
) (string, EntryIdentity, error) {
	if err := ctx.Err(); err != nil {
		return "", EntryIdentity{}, err
	}
	path, err := rootedCapabilityPath(capability)
	if err != nil {
		return "", EntryIdentity{}, err
	}
	if err := validateRootedPath(path); err != nil {
		return "", EntryIdentity{}, failureBeforeVisibility(phaseValidate, path, err)
	}
	anchor, err := openReadParent(path, capability)
	if anchor != nil {
		defer anchor.close()
	}
	if err != nil {
		return "", EntryIdentity{}, failureBeforeVisibility(phaseCaptureIdentity, path, err)
	}
	before, _, err := anchor.observe(anchor.base, path)
	if err != nil {
		return "", EntryIdentity{}, failureBeforeVisibility(phaseCaptureIdentity, path, err)
	}
	if before.kind != entryKindSymlink {
		return "", EntryIdentity{}, failureBeforeVisibility(
			phaseValidate,
			path,
			fmt.Errorf("entry is not a symbolic link"),
		)
	}
	target, err := readRootedSymlinkAt(ctx, anchor.parentFD(), anchor.base)
	if err != nil {
		return "", EntryIdentity{}, failureBeforeVisibility(phaseReadPayload, path, err)
	}
	if err := ctx.Err(); err != nil {
		return "", EntryIdentity{}, err
	}
	after, _, err := anchor.observe(anchor.base, path)
	if err != nil {
		return "", EntryIdentity{}, failureBeforeVisibility(phaseRevalidateEntry, path, err)
	}
	if !before.sameEntry(after) {
		return "", EntryIdentity{}, failureBeforeVisibility(
			phaseRevalidateEntry,
			path,
			fmt.Errorf("symbolic link changed while reading target"),
		)
	}
	return target, before, nil
}

func readRootedSymlinkAt(ctx context.Context, parentFD int, name string) (string, error) {
	for size := 256; size <= maximumSymlinkTargetBytes; size *= 2 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		buffer := make([]byte, size)
		count, err := unix.Readlinkat(parentFD, name, buffer)
		if err != nil {
			return "", err
		}
		if count < len(buffer) {
			return string(buffer[:count]), nil
		}
	}
	return "", errors.New("symbolic link target exceeds 1 MiB")
}

func readRegularFileSnapshotWithFaults(
	ctx context.Context,
	path string,
	capability rootedpath.CommitCapability,
	maximumBytes int64,
	faults faultPlan,
) ([]byte, fs.FileMode, EntryIdentity, error) {
	var limit *int64
	if maximumBytes > 0 {
		limit = &maximumBytes
	}
	return readRegularFileSnapshotWithin(ctx, path, capability, limit, faults, false)
}

// A nil limit retains the unbounded reader; a non-nil zero transfers no payload.
func readRegularFileSnapshotWithin(
	ctx context.Context,
	path string,
	capability rootedpath.CommitCapability,
	maximumBytes *int64,
	faults faultPlan,
	chargeWork bool,
) ([]byte, fs.FileMode, EntryIdentity, error) {
	var content bytes.Buffer
	mode, id, err := copyRegularFileSnapshotWithin(ctx, path, capability, maximumBytes, faults, chargeWork, &content)
	if err != nil {
		return nil, 0, EntryIdentity{}, err
	}
	return content.Bytes(), mode, id, nil
}

func copyRegularFileSnapshotWithin(ctx context.Context, path string, capability rootedpath.CommitCapability, maximumBytes *int64, faults faultPlan, chargeWork bool, sink io.Writer) (fs.FileMode, EntryIdentity, error) {
	var validationErr error
	if capability == nil {
		validationErr = validateCommitPath(path)
	} else {
		validationErr = validateRootedPath(path)
	}
	if validationErr != nil {
		return 0, EntryIdentity{}, newFailure(failureUncommitted, phaseValidate, path, validationErr)
	}
	if err := faults.check(ctx, phaseValidate); err != nil {
		return 0, EntryIdentity{}, newFailure(failureUncommitted, phaseValidate, path, err)
	}
	if chargeWork {
		if err := capability.AdmitPhysicalWork(0, 1, 0); err != nil {
			return 0, EntryIdentity{}, failureBeforeVisibility(phaseReadPayload, path, err)
		}
	}
	anchor, err := openReadParent(path, capability)
	if anchor != nil {
		defer anchor.close()
	}
	if err != nil {
		return 0, EntryIdentity{}, failureBeforeVisibility(phaseCaptureIdentity, path, err)
	}
	expected, stat, err := anchor.observe(anchor.base, path)
	if err != nil {
		return 0, EntryIdentity{}, failureBeforeVisibility(phaseCaptureIdentity, path, err)
	}
	if capability != nil && expected.kind == entryKindSymlink {
		return 0, EntryIdentity{}, failureBeforeVisibility(
			phaseCaptureIdentity,
			path,
			rootedFinalSymlinkFailure(path),
		)
	}
	if expected.kind != entryKindRegular {
		return 0, EntryIdentity{}, failureBeforeVisibility(phaseValidate, path, fmt.Errorf("entry is not a regular file"))
	}
	if err := validateOwnedStat(path, &stat); err != nil {
		return 0, EntryIdentity{}, failureBeforeVisibility(phaseValidate, path, err)
	}
	if maximumBytes != nil && stat.Size > *maximumBytes {
		return 0, EntryIdentity{}, failureBeforeVisibility(
			phaseReadPayload,
			path,
			newRegularFileReadLimitError(*maximumBytes, stat.Size),
		)
	}
	if chargeWork {
		if err := capability.AdmitPhysicalWork(0, 0, stat.Size); err != nil {
			return 0, EntryIdentity{}, failureBeforeVisibility(phaseReadPayload, path, err)
		}
		observedSize := stat.Size
		maximumBytes = &observedSize
	}
	fd, _, err := anchor.openExpected(anchor.base, path, expected)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			if _, _, verifyErr := anchor.requireExpected(anchor.base, path, expected); verifyErr == nil {
				err = fmt.Errorf("%w: %w", mutationfs.ErrRegularFileOpenPermission, err)
			} else {
				err = errors.Join(err, verifyErr)
			}
		}
		return 0, EntryIdentity{}, failureBeforeVisibility(phaseRevalidateEntry, path, err)
	}
	defer unix.Close(fd)
	if capability != nil {
		if err := capability.ValidateDirectoryHandle(uintptr(fd)); err != nil {
			return 0, EntryIdentity{}, failureBeforeVisibility(phaseValidate, path, err)
		}
	}

	var total int64
	buffer := make([]byte, 32*1024)
	for {
		if err := faults.check(ctx, phaseReadPayload); err != nil {
			return 0, EntryIdentity{}, failureBeforeVisibility(phaseReadPayload, path, err)
		}
		readBuffer := buffer
		if maximumBytes != nil {
			remaining := *maximumBytes - total
			if remaining == 0 {
				break
			}
			if remaining < int64(len(readBuffer)) {
				readBuffer = readBuffer[:int(remaining)]
			}
		}
		count, readErr := faults.readPayload(readBuffer, func(value []byte) (int, error) {
			return unix.Read(fd, value)
		})
		if count > 0 {
			if n, err := sink.Write(buffer[:count]); err != nil || n != count {
				return 0, EntryIdentity{}, failureBeforeVisibility(phaseReadPayload, path, errors.Join(err, io.ErrShortWrite))
			}
			total += int64(count)
		}
		if readErr == unix.EINTR {
			continue
		}
		if readErr != nil {
			return 0, EntryIdentity{}, failureBeforeVisibility(phaseReadPayload, path, readErr)
		}
		if count == 0 {
			break
		}
	}
	if maximumBytes != nil {
		var payloadStat unix.Stat_t
		if err := unix.Fstat(fd, &payloadStat); err != nil {
			return 0, EntryIdentity{}, failureBeforeVisibility(phaseReadPayload, path, err)
		}
		if payloadStat.Size > *maximumBytes {
			return 0, EntryIdentity{}, failureBeforeVisibility(phaseReadPayload, path, newRegularFileReadLimitError(*maximumBytes, payloadStat.Size))
		}
	}
	if err := faults.check(ctx, phaseRevalidateEntry); err != nil {
		return 0, EntryIdentity{}, failureBeforeVisibility(phaseRevalidateEntry, path, err)
	}
	observed, _, err := anchor.requireExpected(anchor.base, path, expected)
	if err != nil || !expected.sameEntry(observed) {
		if err == nil {
			err = fmt.Errorf("entry identity changed while reading")
		}
		return 0, EntryIdentity{}, failureBeforeVisibility(phaseRevalidateEntry, path, err)
	}
	if err := anchor.verifyChain(); err != nil {
		return 0, EntryIdentity{}, failureBeforeVisibility(phaseRevalidateEntry, path, err)
	}
	var final unix.Stat_t
	if err := unix.Fstat(fd, &final); err != nil {
		return 0, EntryIdentity{}, failureBeforeVisibility(phaseRevalidateEntry, path, err)
	}
	if err := validateOwnedStat(path, &final); err != nil {
		return 0, EntryIdentity{}, failureBeforeVisibility(phaseRevalidateEntry, path, err)
	}
	if maximumBytes != nil {
		if final.Size > *maximumBytes {
			return 0, EntryIdentity{}, failureBeforeVisibility(phaseReadPayload, path, newRegularFileReadLimitError(*maximumBytes, final.Size))
		}
		if final.Size != total {
			return 0, EntryIdentity{}, failureBeforeVisibility(phaseRevalidateEntry, path, fmt.Errorf("file size changed during bounded read"))
		}
	}
	return fs.FileMode(final.Mode).Perm(), expected, nil
}

func newRegularFileSnapshot(
	content []byte,
	mode fs.FileMode,
	identity EntryIdentity,
) (mutationfs.RegularFileSnapshot, error) {
	return mutationfs.NewRegularFileSnapshot(content, mode, identity)
}
