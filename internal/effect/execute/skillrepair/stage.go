package skillrepair

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/storage/commit"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
)

// StageBlobs streams only this exact plan's displaced and published images
// into the unpublished operation directory. No skill member is changed here.
func (p Plan) StageBlobs(ctx context.Context, placement record.SkillPlacement, blobs []record.SkillBlob, writer mutationfs.RootedTreeWriter) error {
	want, err := placement.Fingerprint()
	if err != nil {
		return err
	}
	got, err := p.placement.Fingerprint()
	if err != nil || p.fingerprint == "" || got != want {
		return errors.Join(fmt.Errorf("skill blob stage does not match selected plan"), err)
	}
	desired := make(map[string]record.SkillBlob)
	for _, blob := range blobs {
		if !blob.Before {
			desired[blob.Member] = blob
			continue
		}
		capability, err := p.options.Namespace.AcquireMember(p.options.Destination, blob.Member)
		if err != nil {
			return err
		}
		copyErr := func() error {
			defer capability.Close()
			sink, err := beginBlob(writer, blob)
			if err != nil {
				return err
			}
			mode, id, err := commit.CopyRootedSkillFile(ctx, capability, blob.State.Size, sink)
			if err == nil && (mode != blob.State.Mode || !mutationfs.SameEntryObject(p.qualified[blob.Member], id)) {
				err = fmt.Errorf("displaced skill member changed before staging")
			}
			return errors.Join(err, sink.finish(err))
		}()
		if copyErr != nil {
			return copyErr
		}
	}
	if len(desired) == 0 {
		return nil
	}
	limit, err := access.NewTraversalLimit(artifact.MaximumInstalledTreeEntries+1, artifact.MaximumInstalledTreeBytes)
	if err != nil {
		return err
	}
	structure, err := access.NewTreeStructureLimit(artifact.MaximumInstalledTreeEntries, artifact.MaximumInstalledTreeDepth)
	if err != nil {
		return err
	}
	return p.options.Source.CopyVerifiedWithLimits(ctx, p.options.Desired, sourceBlobs{desired, writer}, limit, structure)
}

type sourceBlobs struct {
	files  map[string]record.SkillBlob
	writer mutationfs.RootedTreeWriter
}

func (sourceBlobs) BeginDirectory(string, fs.FileMode) error { return nil }
func (sourceBlobs) EndDirectory(string, fs.FileMode) error   { return nil }
func (s sourceBlobs) OpenFile(name string, _ fs.FileMode, size int64) (io.WriteCloser, error) {
	blob, ok := s.files[name]
	if !ok {
		return discardFile{}, nil
	}
	if size != blob.State.Size {
		return nil, fmt.Errorf("desired skill blob size changed")
	}
	return beginBlob(s.writer, blob)
}

type discardFile struct{}

func (discardFile) Write(p []byte) (int, error) { return len(p), nil }
func (discardFile) Close() error                { return nil }

type blobWriter struct {
	stream *io.PipeWriter
	done   <-chan error
	data   io.Writer
	verify func() error
}

func beginBlob(writer mutationfs.RootedTreeWriter, blob record.SkillBlob) (*blobWriter, error) {
	name, err := mutationfs.NewTreeRelativePath(record.SkillBlobDirectory, blob.Name)
	if err != nil {
		return nil, err
	}
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() { err := writer.WriteFile(name, record.Mode, r); _ = r.CloseWithError(err); done <- err }()
	sha := sha256.New()
	return &blobWriter{w, done, io.MultiWriter(w, sha), func() error {
		if fmt.Sprintf("sha256:%x", sha.Sum(nil)) != blob.State.Digest {
			return fmt.Errorf("skill member payload changed before staging")
		}
		return nil
	}}, nil
}
func (w *blobWriter) Write(p []byte) (int, error) { return w.data.Write(p) }
func (w *blobWriter) Close() error                { return w.finish(nil) }
func (w *blobWriter) finish(cause error) error {
	if cause == nil {
		cause = w.verify()
	}
	return errors.Join(cause, w.stream.CloseWithError(cause), <-w.done)
}
