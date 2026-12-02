package commit

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"

	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

func WriteRootedSkillFile(ctx context.Context, capability rootedpath.CommitCapability, size int64, digest string, group string, copyContent func(io.Writer) error, mode fs.FileMode, expected mutationfs.EntryIdentity) error {
	return writeRootedSelectedFile(ctx, capability, size, digest, group, copyContent, mode, expected, nil)
}

func WriteRootedSelectedFile(ctx context.Context, capability rootedpath.CommitCapability, size int64, digest, group string, copyContent func(io.Writer) error, mode fs.FileMode, expected, parent mutationfs.EntryIdentity) error {
	if parent == nil {
		return errors.Join(fmt.Errorf("selected file requires its retained parent witness"), capability.Close())
	}
	return writeRootedSelectedFile(ctx, capability, size, digest, group, copyContent, mode, expected, parent)
}

func writeRootedSelectedFile(ctx context.Context, capability rootedpath.CommitCapability, size int64, digest, group string, copyContent func(io.Writer) error, mode fs.FileMode, expected, parent mutationfs.EntryIdentity) error {
	var request FileCommit
	var err error
	if expected == nil {
		request, err = NewRootedFileCreate(capability, nil, mode)
	} else {
		request, err = rootedFileReplacement(capability, nil, mode, expected)
	}
	if err != nil {
		_ = capability.Close()
		return err
	}
	if parent != nil {
		witness, err := concreteEntryIdentity(parent)
		if err != nil || witness.kind != entryKindDirectory || witness.path != filepath.Dir(request.path) {
			return errors.Join(fmt.Errorf("selected file parent witness does not identify the bound parent"), err, capability.Close())
		}
		request.expectedParent = witness
	}
	request.noAncestorCreation = true
	request.stream = &fileStream{size: size, digest: digest, group: group, copy: copyContent}
	return CommitFile(ctx, request)
}

func PrepareRootedSkillDirectory(ctx context.Context, capability rootedpath.CommitCapability, mode fs.FileMode, group string) (mutationfs.PreparedRootedTree, error) {
	limits, err := mutationfs.NewTreeTraversalLimits(0, 0, 0)
	if err != nil {
		return nil, err
	}
	prepared, err := prepareRootedSkillDirectory(ctx, capability, limits, func(writer mutationfs.RootedTreeWriter) error {
		return writer.SetRootMode(mode)
	})
	if err != nil {
		return nil, err
	}
	if err := requirePreparedSkillDirectoryGroup(prepared, group); err != nil {
		return nil, errors.Join(err, prepared.Abort(context.WithoutCancel(ctx)))
	}
	return prepared, nil
}

type fileStream struct {
	size   int64
	digest string
	group  string
	copy   func(io.Writer) error
}

func (r FileCommit) payloadSize() int64 {
	if r.stream != nil {
		return r.stream.size
	}
	return int64(len(r.payload))
}

func (s fileStream) verify(sink io.Writer, supply func(io.Writer) error) error {
	if supply == nil || s.size < 0 {
		return fmt.Errorf("skill file payload stream is unavailable")
	}
	digest := sha256.New()
	writer := &fileStreamWriter{writer: io.MultiWriter(sink, digest), remaining: s.size}
	if err := supply(writer); err != nil {
		return err
	}
	if writer.remaining != 0 || fmt.Sprintf("sha256:%x", digest.Sum(nil)) != s.digest {
		return fmt.Errorf("skill file payload does not match recorded size and digest")
	}
	return nil
}

type fileStreamWriter struct {
	writer    io.Writer
	remaining int64
}

func (w *fileStreamWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, fmt.Errorf("skill file payload exceeds recorded size")
	}
	n, err := w.writer.Write(p)
	w.remaining -= int64(n)
	return n, err
}
