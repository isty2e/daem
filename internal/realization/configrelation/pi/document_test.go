package pi_test

import (
	"slices"
	"strings"
	"testing"

	piconfig "github.com/isty2e/daem/internal/realization/configrelation/pi"
)

func TestPackageSourcesDecodesExactKeysWithoutInterpretingOptions(t *testing.T) {
	input := []byte(`{"Packages":true,"\u0070ackages":[{"source":"npm:b","n":1e999},"npm:\u0061"]}`)
	if got, err := piconfig.PackageSources(input); err != nil || !slices.Equal(got, []string{"npm:b", "npm:a"}) {
		t.Fatalf("sources = %q, error = %v", got, err)
	}
}

func TestPackageSourcesRejectsNonPiJSONAndUnsupportedRows(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "comment", content: `{"packages":[/* no */"a"]}`},
		{name: "duplicate key", content: `{"packages":[],"packages":[]}`},
		{name: "nested duplicate key", content: `{"unknown":{"x":1,"x":2},"packages":[]}`},
		{name: "null", content: `{"packages":null}`},
		{name: "null row", content: `{"packages":[null]}`},
		{name: "null object source", content: `{"packages":[{"source":null}]}`},
		{name: "scalar row", content: `{"packages":[1]}`},
		{name: "missing source", content: `{"packages":[{"autoload":true}]}`},
		{name: "null root", content: `null`},
		{name: "unknown root", content: `[]`},
		{name: "multiple values", content: `{"packages":[]} []`},
		{name: "trailing comma", content: `{"packages":["a",]}`},
		{name: "escaped NUL source", content: `{"packages":["npm:a\u0000b"]}`},
		{name: "UTF-8 BOM", content: "\ufeff" + `{"packages":[]}`},
		{name: "bidi source", content: `{"packages":["npm:a\u202eb"]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got, err := piconfig.PackageSources([]byte(test.content)); err == nil || got != nil {
				t.Fatalf("sources = %q, error = %v", got, err)
			}
		})
	}
}

func TestPackageSourcesRejectsExcessiveDepth(t *testing.T) {
	content := `{"nested":` + strings.Repeat("[", 33) + "0" + strings.Repeat("]", 33) + "}"
	if _, err := piconfig.PackageSources([]byte(content)); err == nil {
		t.Fatal("accepted deeply nested Pi settings")
	}
}
