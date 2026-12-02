package selectedfile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/isty2e/daem/internal/effect/journal/record"
)

func (p Plan) StageBlobs(ctx context.Context, blobs []record.SelectedFileBlob, openImage func(string) (io.WriteCloser, error)) error {
	before, after := "", ""
	for _, blob := range blobs {
		if blob.Before {
			before = blob.Name
		} else {
			after = blob.Name
		}
	}

	b := binding{p.options.Namespace, p.options.Destination, p.options.Filesystem}
	parent, err := b.observeParent(ctx)
	if err != nil {
		return err
	}
	if parent.ObjectFingerprint() != p.placement.ParentObject || parent.MountFingerprint() != p.placement.ParentMount {
		return fmt.Errorf("selected file parent changed before capture")
	}

	var displaced io.WriteCloser
	if before != "" {
		displaced, err = openImage(before)
		if err != nil {
			return err
		}
	}
	live, err := b.observe(ctx, p.placement.Before.Size, displaced)
	if displaced != nil {
		err = errors.Join(err, displaced.Close())
	}
	if err != nil {
		return err
	}
	if live.image != p.placement.Before || (p.identity != nil && !p.identity.Equal(live.identity)) {
		return fmt.Errorf("selected file changed before capture")
	}
	if p.placement.Before != p.placement.After {
		group, err := b.writableGroup(ctx)
		if err != nil {
			return err
		}
		if group != p.placement.After.Group {
			return fmt.Errorf("selected file creation group changed before capture")
		}
	}

	return copyFileSource(ctx, p.options.Source, p.options.Desired, fileSink{open: func(_ fs.FileMode, size int64) (io.WriteCloser, error) {
		if size != p.placement.After.Size {
			return nil, fmt.Errorf("locked selected file changed size")
		}
		if after == "" {
			return discardCloser{io.Discard}, nil
		}
		return openImage(after)
	}})
}

type discardCloser struct{ io.Writer }

func (discardCloser) Close() error { return nil }
