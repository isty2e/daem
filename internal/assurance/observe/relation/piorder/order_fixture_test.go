package piorder_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/assurance/observe/pipackage"
	"github.com/isty2e/daem/internal/assurance/observe/relation/piorder"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

type settingsOrderFixture struct {
	Settings pipackage.SettingsInput
	piorder.LoadedOrderInput
}

func readFixtureOrder(input settingsOrderFixture) (piorder.OrderObservation, error) {
	path, err := pipackage.SettingsPath(input.Settings)
	if err != nil {
		return piorder.OrderObservation{}, err
	}
	document, err := pipackage.ReadSettingsDocument(input.Settings.Scope, path)
	if err != nil {
		return piorder.OrderObservation{}, err
	}
	ctx, err := extensiontopology.NewLocalSourceContext(filepath.Dir(path), input.CommandContext.HomeRoot())
	if err != nil {
		return piorder.OrderObservation{}, err
	}
	input.SettingsContext = ctx
	input.Document = document
	return piorder.ReconstructOrder(input.LoadedOrderInput)
}

func writeSettings(t *testing.T, path string, content string) {
	t.Helper()
	writeSettingsBytes(t, path, []byte(content))
}

func writeSettingsBytes(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}
