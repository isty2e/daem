package filerepair

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
)

type fileSink struct {
	open func(fs.FileMode, int64) (io.WriteCloser, error)
}

func (fileSink) BeginDirectory(string, fs.FileMode) error {
	return fmt.Errorf("selected file source unexpectedly contains a directory")
}

func (fileSink) EndDirectory(string, fs.FileMode) error {
	return fmt.Errorf("selected file source unexpectedly contains a directory")
}

func (s fileSink) OpenFile(name string, mode fs.FileMode, size int64) (io.WriteCloser, error) {
	if name != "." {
		return nil, fmt.Errorf("selected file source must be a root regular file")
	}
	return s.open(mode, size)
}

func copyFileSource(ctx context.Context, view access.View, desired artifact.ExactIdentity, sink fileSink) error {
	if desired.Kind() != artifact.ArtifactKindFile {
		return fmt.Errorf("selected file requires a regular-file artifact")
	}
	limit, err := access.NewTraversalLimit(1, artifact.MaximumInstalledTreeBytes)
	if err != nil {
		return err
	}
	structure, err := access.NewTreeStructureLimit(0, 0)
	if err != nil {
		return err
	}
	return view.CopyVerifiedWithLimits(ctx, desired, sink, limit, structure)
}

func sourceImage(ctx context.Context, view access.View, desired artifact.ExactIdentity, outputHash artifact.ContentHash, executable bool) (image record.SelectedFileImage, installed artifact.ContentHash, resultErr error) {
	var seen bool
	err := copyFileSource(ctx, view, desired, fileSink{open: func(mode fs.FileMode, size int64) (io.WriteCloser, error) {
		if seen {
			return nil, fmt.Errorf("selected source yielded more than one file")
		}
		seen = true
		// The verified stream is the supplied file; its locked materialization
		// can select a different executable class without changing the bytes.
		image = record.SelectedFileImage{Present: true, Size: size, Mode: 0o600}
		if executable {
			image.Mode = 0o700
		}
		r, w := io.Pipe()
		done := make(chan error, 1)
		go func() {
			hash := sha256.New()
			hashes, err := artifact.FileHashesFromReader(ctx, io.TeeReader(r, hash), size, executable)
			if err == nil && hashes.Source != outputHash {
				err = fmt.Errorf("selected source does not match locked file materialization")
			}
			if err == nil {
				image.Digest = fmt.Sprintf("sha256:%x", hash.Sum(nil))
				installed = hashes.Installed
			}
			_ = r.CloseWithError(err)
			done <- err
		}()
		return &closedStream{data: w, close: func(cause error) error { return errors.Join(w.CloseWithError(cause), <-done) }}, nil
	}})
	if err != nil {
		return record.SelectedFileImage{}, "", err
	}
	if !seen {
		return record.SelectedFileImage{}, "", fmt.Errorf("selected source contains no regular file")
	}
	return image, installed, nil
}

type closedStream struct {
	data  io.Writer
	close func(error) error
}

func (w *closedStream) Write(p []byte) (int, error) { return w.data.Write(p) }
func (w *closedStream) Close() error                { return w.close(nil) }

func stageImage(writer mutationfs.RootedTreeWriter, blob record.SelectedFileBlob) (*closedStream, error) {
	name, err := mutationfs.NewTreeRelativePath(record.SkillBlobDirectory, blob.Name)
	if err != nil {
		return nil, err
	}
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := writer.WriteFile(name, record.Mode, r)
		_ = r.CloseWithError(err)
		done <- err
	}()
	hash := sha256.New()
	return &closedStream{data: io.MultiWriter(w, hash), close: func(cause error) error {
		if cause == nil && fmt.Sprintf("sha256:%x", hash.Sum(nil)) != blob.Image.Digest {
			cause = fmt.Errorf("selected file image changed during capture")
		}
		return errors.Join(cause, w.CloseWithError(cause), <-done)
	}}, nil
}
