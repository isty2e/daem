package selectedskill

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
	"github.com/isty2e/daem/internal/effect/storage/commit"
)

// StageBlobs streams only this exact plan's displaced and published images
// into the unpublished operation directory. No skill member is changed here.
func (p Plan) StageBlobs(ctx context.Context, blobs []record.SkillBlob, openImage func(string) (io.WriteCloser, error)) error {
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
			sink, err := openImage(blob.Name)
			if err != nil {
				return err
			}
			mode, id, err := commit.CopyRootedSkillFile(ctx, capability, blob.State.Size, sink)
			if err == nil && (mode != blob.State.Mode || !mutationfs.SameEntryObject(p.qualified[blob.Member], id)) {
				err = fmt.Errorf("displaced skill member changed before staging")
			}
			return errors.Join(err, sink.Close())
		}()
		if copyErr != nil {
			return copyErr
		}
	}
	return copySkillSource(ctx, p.options.Source, p.options.Desired, sourceBlobs{desired, openImage})
}

type sourceBlobs struct {
	files     map[string]record.SkillBlob
	openImage func(string) (io.WriteCloser, error)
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
	return s.openImage(blob.Name)
}

type discardFile struct{}

func (discardFile) Write(p []byte) (int, error) { return len(p), nil }
func (discardFile) Close() error                { return nil }
