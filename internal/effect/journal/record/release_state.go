package record

import (
	"fmt"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

const (
	StateReleaseVersion            = 29
	StateBeforeName                = "state.before"
	StateAfterName                 = "state.after"
	MaximumReleaseStateBytes int64 = 16 << 20
)

func SupportsManagementReleaseVersion(version int) bool {
	return version == ManagementReleaseVersion || version == StateReleaseVersion
}

// StateStorage binds the single State control to its existing parent and
// private journal members. A zero length denotes an omitted image.
type StateStorage struct {
	Parent      rootedpath.AuthorityProvenance
	BeforeBytes int64
	AfterBytes  int64
}

func (storage StateStorage) validate(controls []ReleaseControl) error {
	if err := storage.Parent.Validate(); err != nil {
		return err
	}
	if len(controls) != 1 || controls[0].Role != ReleaseState {
		return fmt.Errorf("a State release requires exactly one State control")
	}
	for _, image := range storage.images(controls[0]) {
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

func (storage StateStorage) images(control ReleaseControl) [2]StateImage {
	return [2]StateImage{
		{Name: StateAfterName, Size: storage.AfterBytes, SHA256: control.AfterSHA256},
		{Name: StateBeforeName, Size: storage.BeforeBytes, SHA256: control.BeforeSHA256},
	}
}

func (release ManagementRelease) StateStorage() (StateStorage, bool) {
	if release.input.Storage == nil {
		return StateStorage{}, false
	}
	return *release.input.Storage, true
}

// StateImages lists the exact private files in journal traversal order.
func (release ManagementRelease) StateImages() []StateImage {
	storage, ok := release.StateStorage()
	if !ok {
		return nil
	}
	var files []StateImage
	for _, image := range storage.images(release.input.Controls[0]) {
		if image.Size != 0 {
			files = append(files, image)
		}
	}
	return files
}

// RequiredStateImage selects the journal member for this phase. Recorded
// absence has no member. Retention uses the same image in both phases.
func (release ManagementRelease) RequiredStateImage(committed bool) StateImage {
	storage, ok := release.StateStorage()
	if !ok {
		return StateImage{}
	}
	required := StateBeforeName
	if committed && storage.AfterBytes != 0 {
		required = StateAfterName
	}
	for _, image := range release.StateImages() {
		if image.Name == required {
			return image
		}
	}
	return StateImage{}
}
