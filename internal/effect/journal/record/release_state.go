package record

import (
	"fmt"
	"io/fs"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

const (
	StateBeforeName                = "state.before"
	StateAfterName                 = "state.after"
	MaximumReleaseStateBytes int64 = 16 << 20
)

// StateStorage binds the single State control to its existing parent and
// private journal members. A zero length denotes an omitted image.
type StateStorage struct {
	BeforeSHA256 string
	BeforeMode   fs.FileMode
	AfterSHA256  string
	Parent       rootedpath.AuthorityProvenance
	BeforeBytes  int64
	AfterBytes   int64
}

func (storage StateStorage) validate() error {
	if err := storage.Parent.Validate(); err != nil {
		return err
	}
	if storage.BeforeSHA256 != "" {
		if !isReleaseSHA256(storage.BeforeSHA256) || storage.BeforeMode == 0 || storage.BeforeMode&^fs.ModePerm != 0 {
			return fmt.Errorf("management release has invalid before-image facts")
		}
	} else if storage.BeforeMode != 0 {
		return fmt.Errorf("management release absent before-image carries mode")
	}
	if storage.AfterSHA256 != "" {
		if storage.BeforeSHA256 == "" || !isReleaseSHA256(storage.AfterSHA256) || storage.BeforeSHA256 == storage.AfterSHA256 {
			return fmt.Errorf("management release writes require distinct existing file images")
		}
	}
	for _, image := range storage.images() {
		if image.Size < 0 || image.Size > MaximumReleaseStateBytes || (image.Size == 0) != (image.SHA256 == "") {
			return fmt.Errorf("management release has invalid %s size or digest", image.Name)
		}
	}
	return nil
}

type StateImage struct {
	Name   string
	Size   int64
	SHA256 string
}

func (image StateImage) Verify(content []byte) error {
	if image.Size != int64(len(content)) || image.Size == 0 || Fingerprint(content) != image.SHA256 {
		return fmt.Errorf("management release %s differs from its recorded image", image.Name)
	}
	return nil
}

func (storage StateStorage) images() [2]StateImage {
	return [2]StateImage{
		{Name: StateAfterName, Size: storage.AfterBytes, SHA256: storage.AfterSHA256},
		{Name: StateBeforeName, Size: storage.BeforeBytes, SHA256: storage.BeforeSHA256},
	}
}

func (release ManagementRelease) StateStorage() StateStorage { return release.input.Storage }

// StateImages lists the exact private files in journal traversal order.
func (release ManagementRelease) StateImages() []StateImage {
	var files []StateImage
	for _, image := range release.input.Storage.images() {
		if image.Size != 0 {
			files = append(files, image)
		}
	}
	return files
}

// RequiredStateImage selects the journal member for this phase. Recorded
// absence has no member. Retention uses the same image in both phases.
func (release ManagementRelease) RequiredStateImage(committed bool) StateImage {
	required := StateBeforeName
	if committed && release.input.Storage.AfterBytes != 0 {
		required = StateAfterName
	}
	for _, image := range release.StateImages() {
		if image.Name == required {
			return image
		}
	}
	return StateImage{}
}
