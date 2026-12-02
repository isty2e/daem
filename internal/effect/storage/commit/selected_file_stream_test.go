//go:build darwin || linux || windows

package commit

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

func TestSelectedFilePublishesOnlyVerifiedStream(t *testing.T) {
	const original, desired = "old content", "new content"
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(desired)))

	for _, tc := range []struct{ name, stream, want string }{
		{"verified", desired, desired},
		{"wrong digest", "bad content", original},
		{"short", "new", original},
		{"too long", desired + "!", original},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "guide.md")
			create, err := NewFileCreate(path, []byte(original), 0o600)
			if err != nil {
				t.Fatal(err)
			}
			if err := CommitFile(t.Context(), create); err != nil {
				t.Fatal(err)
			}
			root, dest, err := rootedpath.CaptureDestination(path)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			capability, err := root.Acquire(dest)
			if err != nil {
				t.Fatal(err)
			}
			defer capability.Close()

			parent, err := CaptureRootedSelectedFileParent(t.Context(), capability)
			if err != nil {
				t.Fatal(err)
			}
			hash, mode, file, err := HashRootedSkillFile(t.Context(), capability, int64(len(original)))
			if err != nil || hash != sha256.Sum256([]byte(original)) {
				t.Fatalf("read selected file: digest %x, err %v", hash, err)
			}
			group, err := ObserveRootedSkillGroup(t.Context(), capability, file)
			if err != nil {
				t.Fatal(err)
			}

			err = WriteRootedSelectedFile(t.Context(), capability, int64(len(desired)), digest, group, func(w io.Writer) error {
				_, err := io.WriteString(w, tc.stream)
				return err
			}, mode, file, parent)
			if (err == nil) != (tc.want == desired) {
				t.Fatalf("publish selected file: %v", err)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != tc.want {
				t.Fatalf("file after publication attempt = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
