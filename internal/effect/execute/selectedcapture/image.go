package selectedcapture

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"

	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
)

type selectedImage struct {
	pipe      *io.PipeWriter
	done      <-chan error
	hash      hash.Hash
	remaining int64
	digest    string
	result    error
}

func openSelectedImage(tree mutationfs.RootedTreeWriter, image record.SelectedPayload) (*selectedImage, error) {
	path, err := mutationfs.NewTreeRelativePath(record.SkillBlobDirectory, image.Name)
	if err != nil {
		return nil, err
	}
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := tree.WriteFile(path, record.Mode, reader)
		_ = reader.CloseWithError(err)
		done <- err
	}()
	return &selectedImage{pipe: writer, done: done, hash: sha256.New(), remaining: image.Size, digest: image.Digest}, nil
}

func (image *selectedImage) Write(bytes []byte) (int, error) {
	if image.done == nil {
		return 0, io.ErrClosedPipe
	}
	if int64(len(bytes)) > image.remaining {
		return 0, fmt.Errorf("journal image exceeds its recorded size")
	}
	n, err := image.pipe.Write(bytes)
	_, _ = image.hash.Write(bytes[:n])
	image.remaining -= int64(n)
	return n, err
}

func (image *selectedImage) Close() error {
	if image.done == nil {
		return image.result
	}
	var err error
	if image.remaining != 0 || fmt.Sprintf("sha256:%x", image.hash.Sum(nil)) != image.digest {
		err = fmt.Errorf("journal image does not match its recorded size and digest")
	}
	return image.finish(err)
}

func (image *selectedImage) finish(cause error) error {
	image.result = errors.Join(cause, image.pipe.CloseWithError(cause), <-image.done)
	image.done = nil
	return image.result
}

func stageImages(writer mutationfs.RootedTreeWriter, payloads []record.SelectedPayload, stage stageSelectedImages) (err error) {
	remaining := make(map[string]record.SelectedPayload, len(payloads))
	for _, p := range payloads {
		remaining[p.Name] = p
	}

	var current *selectedImage
	defer func() {
		if current != nil {
			if current.done != nil {
				err = errors.Join(err, current.finish(fmt.Errorf("journal image was left open")))
			} else if err == nil {
				err = current.result
			}
		}
	}()

	err = stage(func(name string) (io.WriteCloser, error) {
		if current != nil {
			if current.done != nil {
				return nil, fmt.Errorf("previous journal image is still open")
			}
			if current.result != nil {
				return nil, current.result
			}
		}
		payload, ok := remaining[name]
		if !ok {
			return nil, fmt.Errorf("unexpected journal image %q", name)
		}
		delete(remaining, name)
		image, err := openSelectedImage(writer, payload)
		if err != nil {
			return nil, err
		}
		current = image
		return image, nil
	})
	if err == nil && len(remaining) != 0 {
		return fmt.Errorf("selected capture did not stage every recorded image")
	}
	return err
}
