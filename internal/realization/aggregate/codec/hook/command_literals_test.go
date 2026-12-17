package hookcodec

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/isty2e/daem/internal/realization/aggregate/hook"
)

func TestRecordedHookOperands(t *testing.T) {
	const (
		suffix = "/.daem/hook-assets/guard/v1/asset"
		guard  = "/project" + suffix
		aux    = "/data/hook-assets/aux/v2/asset"
	)
	for _, test := range []struct {
		command       string
		paths, opaque []string
	}{
		{"sh '/backup'" + guard + " $HOME", []string{"/backup" + guard}, nil},
		{"awk -f'" + guard + "'", []string{guard}, nil},
		{"awk '-f" + guard + "'", []string{guard}, nil},
		{"sh -ec 'awk -f\"" + guard + "\"'", []string{guard}, nil},
		{"run file://" + guard + " --file=file://" + guard, []string{guard, guard}, nil},
		{"FILE=file://" + guard + " run", []string{guard}, nil},
		{"run --file='" + guard + " backup' " + guard + ".bak", []string{guard + " backup", guard + ".bak"}, nil},
		{"run " + guard + ".bak # " + guard, []string{guard + ".bak"}, nil},

		{"run xfile://" + guard, nil, []string{"xfile://" + guard}},
		{"run -xfile://" + guard, nil, []string{"-xfile://" + guard}},
		{"run -f/" + guard, []string{"/" + guard}, nil},
		{"run -I:" + guard, []string{guard}, nil},
		{`python -c 'run(["-http://` + guard + `"])'`, nil, []string{"-http://" + guard}},
		{"run --file=xfile://" + guard, nil, []string{"--file=xfile://" + guard}},
		{"run =" + guard, nil, []string{"=" + guard}},
		{"run 'bad name=" + guard + "'", nil, []string{"bad name=" + guard}},
		{"run '-f " + guard + "'", nil, []string{"-f " + guard}},
		{"run bad/name=" + guard, nil, []string{"bad/name=" + guard}},
		{"FILE=x=" + guard + " run", nil, []string{"FILE=x=" + guard}},
		{"run --file=x=" + guard, nil, []string{"--file=x=" + guard}},

		{"run --scripts=" + guard + "," + aux, []string{guard + "," + aux}, []string{guard + "," + aux}},
		{"run 'file://" + guard + ":other'", []string{guard + ":other"}, []string{guard + ":other"}},
		{"run '/a;b" + suffix + "'", []string{"/a;b" + suffix}, []string{"/a;b" + suffix}},
		{"run " + guard + ".bak/next", []string{guard + ".bak/next"}, []string{guard + ".bak/next"}},
		{"run " + guard + aux, []string{guard + aux}, []string{guard + aux}},

		{"run '$ROOT'/.daem/hook-'assets'/guard/v1/asset", nil, []string{"$ROOT" + suffix}},
		{"run $ROOT" + suffix + " $HOME " + aux, []string{aux}, []string{"$ROOT" + suffix}},
		{"run " + guard + "$tail " + guard + "$tail", nil, []string{guard + "$tail", guard + "$tail"}},
		{"run ${SCRIPT:-" + guard + "}", nil, []string{"${SCRIPT:-" + guard + "}"}},
		{"run " + guard + "{1..1000000000}", nil, []string{guard + "{1..1000000000}"}},
		{"run " + guard + "*", nil, []string{guard + "*"}},
		{"run '" + guard + "*' " + guard + `\?`, []string{guard + "*", guard + "?"}, nil},

		{"run $(cat " + guard + ".bak)" + aux, []string{guard + ".bak"}, []string{aux}},
		{"run " + guard + ".bak; bad '" + aux, []string{guard + ".bak"}, []string{" bad '" + aux}},
		{"sh -c 'bad \"" + guard + "'", nil, []string{"bad \"" + guard}},

		{`python -c 'run(["-f` + guard + `", "--file=file://` + aux + `"])'`, []string{guard, aux}, nil},
		{`python -c 'run(["-f", "` + guard + `.bak", "xfile://` + aux + `"])'`, []string{guard + ".bak"}, []string{"xfile://" + aux}},
		{`python -c 'run(["/a\b` + suffix + `", "` + aux + `"])'`, []string{aux}, []string{`/a\b` + suffix}},
		{`python -c 'run(["` + guard + `.bak", x` + aux + `])'`, []string{guard + ".bak"}, []string{`, x` + aux + `])`}},
	} {
		content, err := CanonicalHookContribution(commandhook.ContributionInput{
			Event: "Stop", Type: "command", Command: test.command, StatusMessage: guard,
		})
		if err != nil {
			t.Fatal(err)
		}
		paths, opaque, err := (hookJSONCodec{}).RecordedHookOperands(content)
		if err != nil || !slices.Equal(paths, test.paths) || !slices.Equal(opaque, test.opaque) {
			t.Errorf("%q: got paths %q, opaque %q, error %v; want paths %q, opaque %q", test.command, paths, opaque, err, test.paths, test.opaque)
		}
	}
	if _, _, err := (hookJSONCodec{}).RecordedHookOperands(guard); err == nil {
		t.Fatal("accepted an operand instead of a canonical contribution")
	}
}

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
		if got, _ := hookCommandOperands(test.command); !slices.Equal(got, test.paths) {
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
		paths, opaque := hookCommandOperands(command)
		if !slices.Equal(paths, []string{file}) {
			t.Fatalf("literal paths = %q, want whole filename %q", paths, file)
		}
		var candidates []string
		if strings.ContainsAny(tail, ",:;") {
			candidates = []string{file}
		}
		if !slices.Equal(opaque, candidates) {
			t.Fatalf("opaque = %q, want %q", opaque, candidates)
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
		if got, opaque := hookCommandOperands(command.String()); !slices.Equal(got, paths) || len(opaque) != 0 {
			t.Fatalf("literal paths = %q, opaque = %q, want only paths %q", got, opaque, paths)
		}
	})
}
