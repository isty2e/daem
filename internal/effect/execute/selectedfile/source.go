package selectedfile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/isty2e/daem/internal/effect/journal/record"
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
		return &sourceHashStream{w, done}, nil
	}})
	if err != nil {
		return record.SelectedFileImage{}, "", err
	}
	if !seen {
		return record.SelectedFileImage{}, "", fmt.Errorf("selected source contains no regular file")
	}
	return image, installed, nil
}

type sourceHashStream struct {
	*io.PipeWriter
	done <-chan error
}

func (s *sourceHashStream) Close() error {
	return errors.Join(s.PipeWriter.Close(), <-s.done)
}
