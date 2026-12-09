package hookcodec

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLiteralHookPathsPreserveWordBoundaries(t *testing.T) {
	const base = "/project/.daem/hook-assets/guard/v1/asset"
	for _, test := range []struct {
		command string
		paths   []string
	}{
		{"sh '" + base + " backup' --check", []string{base + " backup"}},
		{"run --file=\"" + base + ",copy\" --check", []string{base + ",copy"}},
		{"run " + base + "\\ backup", []string{base + " backup"}},
		{"run '" + base + "'\" copy\"", []string{base + " copy"}},
		{"run --file=file://" + base, []string{base}},
		{"run 'file://other" + base + "'", nil},
		{"run \"$(sh '" + base + "')\"", []string{base}},
		{"sh -c 'exec " + base + " --check'", []string{base}},
		{"sh -c 'exec \"" + base + "\"backup'", []string{base + "backup"}},
		{"sh -c 'exec \"" + base + " backup\" --check'", []string{base + " backup"}},
		{"python3 -c 'Path(\"" + base + "\").read_bytes()'", []string{base}},
		{"python3 -c 'Path(\"" + base + " backup\").read_bytes()'", []string{base + " backup"}},
		{"run \"" + base + "$suffix\"", nil},
		{"run ~user/'" + base[1:] + "'", nil},
		{"run " + base + "{1..1000000000}", nil},
		{"run '" + base + "' # " + base + ".other", []string{base}},
	} {
		if got := literalHookPaths(test.command); !slices.Equal(got, test.paths) {
			t.Errorf("%q: literal paths = %q, want %q", test.command, got, test.paths)
		}
	}
}

func FuzzLiteralHookPaths(f *testing.F) {
	const base = "/a project/.daem/hook-assets/guard/v1/asset"
	f.Add(uint8(0), "")
	f.Add(uint8(0), " backup")
	f.Add(uint8(1), ",backup")
	f.Add(uint8(2), "]backup")
	f.Fuzz(func(t *testing.T, form uint8, tail string) {
		if len(tail) > 18 || !utf8.ValidString(tail) || strings.ContainsAny(tail, "/'\x00") {
			t.Skip()
		}
		file := base + tail
		var command string
		switch form % 3 {
		case 0:
			command = "sh '" + file + "' --check"
		case 1:
			escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "$", "\\$", "`", "\\`").Replace(file)
			command = "runner --file=\"" + escaped + "\" --check"
		default:
			command = "sh -c 'cat \"$1\"' -- '" + file + "'"
		}
		if got := literalHookPaths(command); !slices.Equal(got, []string{file}) {
			t.Fatalf("literal paths = %q, want whole filename %q", got, file)
		}
	})
}

func FuzzLiteralHookPathsAmongOtherArguments(f *testing.F) {
	const base = "/one/.daem/hook-assets/guard/v1/asset"
	choices := []string{base, base + " backup", "/another" + base[4:], "/somewhere/other"}
	f.Add([]byte{2, 0, 1})
	f.Add([]byte{3, 2, 3})
	f.Fuzz(func(t *testing.T, sequence []byte) {
		if len(sequence) == 0 || len(sequence) > 8 {
			t.Skip()
		}
		var command strings.Builder
		var paths []string
		command.WriteString("runner")
		for _, index := range sequence {
			file := choices[int(index)%len(choices)]
			command.WriteString(" '" + file + "'")
			paths = append(paths, file)
		}
		if got := literalHookPaths(command.String()); !slices.Equal(got, paths) {
			t.Fatalf("literal paths = %q, want %q", got, paths)
		}
	})
}
