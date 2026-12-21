package pipackage

import (
	"fmt"
	"path/filepath"

	"github.com/isty2e/daem/internal/assurance/observe/relation/piorder"
	"github.com/isty2e/daem/internal/filesnapshot"
	pihostpath "github.com/isty2e/daem/internal/output/hostpath/pi"
	"github.com/isty2e/daem/internal/realization/aggregate"
	piconfig "github.com/isty2e/daem/internal/realization/configrelation/pi"
	"github.com/isty2e/daem/internal/target"
)

// SettingsInput selects exactly one Pi package settings layer.
type SettingsInput struct {
	ConfigRoot  string
	WorkDir     string
	ProjectRoot string
	Scope       target.Scope
}

// Inventory is one immutable, scope-specific Pi package settings observation.
type Inventory struct {
	scope        target.Scope
	settingsPath string
	settingsBase string
	revision     string
	sources      []string
}

// SettingsPath returns the exact passive authority path consumed by the read.
func (inventory Inventory) SettingsPath() string { return inventory.settingsPath }

// Revision returns a content digest for the selected settings observation.
func (inventory Inventory) Revision() string { return inventory.revision }

// Entry is one exact stored Pi package row plus its parsed host identity.
type Entry struct {
	source           string
	hostLoadIdentity string
	localIdentity    string
}

// Source returns the exact spelling stored in the selected settings file.
func (entry Entry) Source() string { return entry.source }

// HostLoadIdentity returns the source-class-qualified identity used for
// duplicate and order analysis.
func (entry Entry) HostLoadIdentity() string { return entry.hostLoadIdentity }

// LocalIdentity returns the lexical absolute local source identity when the
// row is local.
func (entry Entry) LocalIdentity() (string, bool) {
	return entry.localIdentity, entry.localIdentity != ""
}

// EntriesAdmitted checks every raw source against the import policy before
// resolving any identity, then returns rows in physical settings order.
func (inventory Inventory) EntriesAdmitted(admit func(source string) error) ([]Entry, error) {
	for index, source := range inventory.sources {
		if err := admit(source); err != nil {
			return nil, fmt.Errorf("admit Pi settings package source[%d]: %w", index, err)
		}
	}

	entries := make([]Entry, 0, len(inventory.sources))
	for index, source := range inventory.sources {
		identity, err := inventory.sourceIdentity(source)
		if err != nil {
			return nil, fmt.Errorf("parse Pi settings package source[%d]: %w", index, err)
		}
		entries = append(entries, Entry{
			source:           source,
			hostLoadIdentity: identity.HostLoadIdentity(inventory.scope),
			localIdentity:    identity.LocalPath(),
		})
	}
	return entries, nil
}

func (inventory Inventory) sourceIdentity(source string) (piorder.SourceIdentity, error) {
	return parseSourceIdentity(source, inventory.settingsBase, inventory.scope)
}

// ReadSettingsDocument reads a previously selected Pi path for order reconstruction.
// The order normalizer parses this document in the same way as a shared image.
func ReadSettingsDocument(scope target.Scope, path string) (aggregate.Document, error) {
	content, exists, err := readSettingsFile(scope, path)
	if err != nil {
		return aggregate.Document{}, err
	}
	if !exists {
		return aggregate.AbsentDocument(), nil
	}
	return aggregate.ExistingDocument(content), nil
}

func readSettingsFile(scope target.Scope, path string) ([]byte, bool, error) {
	content, exists, err := filesnapshot.ReadRegularFile(path, piorder.MaximumSettingsBytes)
	if err != nil {
		return nil, false, fmt.Errorf("read Pi %s package settings %q: %w", scope, path, err)
	}
	return content, exists, nil
}

// ReadSettings reads only the selected settings file. A missing file is fresh
// empty evidence; malformed, unstable, symlinked, or unreadable files are
// errors and must never become evidence of absence.
func ReadSettings(input SettingsInput) (Inventory, error) {
	settingsPath, err := SettingsPath(input)
	if err != nil {
		return Inventory{}, err
	}
	content, exists, err := readSettingsFile(input.Scope, settingsPath)
	if err != nil {
		return Inventory{}, err
	}

	var sources []string
	if exists {
		sources, err = piconfig.PackageSources(content)
		if err != nil {
			return Inventory{}, fmt.Errorf("decode Pi %s package settings %q: %w", input.Scope, settingsPath, err)
		}
	}
	return Inventory{
		scope:        input.Scope,
		settingsPath: settingsPath,
		settingsBase: filepath.Dir(settingsPath),
		revision:     piorder.SettingsRevision(content),
		sources:      sources,
	}, nil
}

// SettingsPath resolves the exact settings layer used by Pi package commands.
func SettingsPath(input SettingsInput) (string, error) {
	scope, err := target.ParseScope(string(input.Scope))
	if err != nil {
		return "", fmt.Errorf("Pi settings scope: %w", err)
	}
	switch scope {
	case target.ScopeProject:
		root, err := piorder.CleanPackageRoot("Pi project root", input.ProjectRoot)
		if err != nil {
			return "", err
		}
		return filepath.Join(root, ".pi", "settings.json"), nil
	case target.ScopeGlobal:
		root, err := pihostpath.ResolveAgentRoot(pihostpath.AgentRootInput{
			ExplicitRoot: input.ConfigRoot,
			WorkDir:      input.WorkDir,
		})
		if err != nil {
			return "", err
		}
		return filepath.Join(root, "settings.json"), nil
	default:
		return "", fmt.Errorf("Pi package settings scope %q is not observable", scope)
	}
}
