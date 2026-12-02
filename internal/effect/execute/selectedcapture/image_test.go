package selectedcapture

import (
	"io"
	"io/fs"
	"testing"
	"testing/synctest"

	"github.com/isty2e/daem/internal/effect/journal/record"
	mutationfs "github.com/isty2e/daem/internal/effect/mutation/filesystem"
)

type imageDrain struct{ mutationfs.RootedTreeWriter }

func (imageDrain) WriteFile(_ mutationfs.TreeRelativePath, _ fs.FileMode, content io.Reader) error {
	_, err := io.Copy(io.Discard, content)
	return err
}

func TestImageStageJoinsAnUnclosedStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := record.SelectedPayload{Name: "before", Digest: record.Fingerprint(nil)}
		second := record.SelectedPayload{Name: "after", Digest: record.Fingerprint(nil)}
		var unclosed io.WriteCloser
		err := stageImages(imageDrain{}, []record.SelectedPayload{first, second}, func(open func(string) (io.WriteCloser, error)) error {
			var err error
			unclosed, err = open(first.Name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := open(second.Name); err == nil {
				t.Error("second image opened before the first was closed")
			}
			return nil
		})
		if err == nil {
			t.Fatal("stage accepted an unclosed image")
		}
		if err := unclosed.Close(); err == nil {
			t.Fatal("aborted image subsequently reported success")
		}
	})
}
