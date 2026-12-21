package piorder

import (
	"fmt"
	"path/filepath"
	"strings"

	observerelation "github.com/isty2e/daem/internal/assurance/observe/relation"
	desiredextension "github.com/isty2e/daem/internal/desired/extension"
	piconfig "github.com/isty2e/daem/internal/realization/configrelation/pi"
	hostrelation "github.com/isty2e/daem/internal/realization/relation"
	"github.com/isty2e/daem/internal/target"
	extensiontopology "github.com/isty2e/daem/internal/topology/extension"
)

// CleanPackageRoot validates a lexical Pi package root before it is used for
// observation or bound to a relation in a journal.
func CleanPackageRoot(label, root string) (string, error) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(root) != root {
		return "", fmt.Errorf("%s must be non-empty and trimmed", label)
	}
	if strings.ContainsRune(root, '\x00') {
		return "", fmt.Errorf("%s must not contain a NUL byte", label)
	}
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("%s must be absolute", label)
	}
	return filepath.Clean(root), nil
}

type sourceKind string

const (
	sourceKindNPM   sourceKind = "npm"
	sourceKindGit   sourceKind = "git"
	sourceKindLocal sourceKind = "local"
)

type SourceIdentity struct {
	kind sourceKind
	key  string
}

// HostLoadIdentityForContext uses selected lexical roots without consulting the
// process environment or filesystem. It supplies no package or path authority.
func HostLoadIdentityForContext(source string, scope target.Scope, context extensiontopology.LocalSourceContext) (string, error) {
	identity, err := sourceIdentityForContext(source, scope, context)
	if err != nil {
		return "", err
	}
	return identity.HostLoadIdentity(scope), nil
}

func (identity SourceIdentity) HostLoadIdentity(scope target.Scope) string {
	if identity.kind == sourceKindLocal {
		return string(identity.kind) + ":" + string(scope) + ":" + identity.key
	}
	return string(identity.kind) + ":" + identity.key
}

func sourceIdentityForContext(source string, scope target.Scope, context extensiontopology.LocalSourceContext) (SourceIdentity, error) {
	interpreted, err := InterpretPackageSource(source, scope)
	if err != nil {
		return SourceIdentity{}, err
	}
	return ResolveSourceIdentity(interpreted, context)
}

func (selection orderSelection) settingsIdentity(key observerelation.CorrelationKey) (string, hostrelation.HostLoadIdentity, error) {
	source := string(key.ExpectedRelation().SubjectKey())
	identity, err := sourceIdentityForContext(source, selection.capability.Scope(), selection.commandContext)
	if err != nil {
		return "", "", err
	}
	stored, err := identity.SettingsSource(source, selection.settingsContext.BaseRoot())
	if err != nil {
		return "", "", err
	}
	return stored, hostrelation.HostLoadIdentity(identity.HostLoadIdentity(selection.capability.Scope())), nil
}

func (identity SourceIdentity) LocalPath() string {
	if identity.kind == sourceKindLocal {
		return identity.key
	}
	return ""
}

func (identity SourceIdentity) SettingsSource(source, settingsBase string) (string, error) {
	if identity.kind != sourceKindLocal {
		return source, nil
	}
	relative, err := filepath.Rel(settingsBase, identity.key)
	if err != nil {
		return "", fmt.Errorf("derive Pi local settings source: %w", err)
	}
	if relative == "" {
		return ".", nil
	}
	return relative, nil
}

func InterpretPackageSource(source string, scope target.Scope) (extensiontopology.CarrierSource, error) {
	if err := piconfig.ValidatePackageSource(source); err != nil {
		return extensiontopology.CarrierSource{}, err
	}
	ref, err := desiredextension.NewSourceRef(desiredextension.SourceKindHostSource, source)
	if err != nil {
		return extensiontopology.CarrierSource{}, err
	}
	key, err := desiredextension.NewCarrierKey(
		desiredextension.CarrierPiPackage,
		target.TargetPi,
		scope,
		ref,
	)
	if err != nil {
		return extensiontopology.CarrierSource{}, err
	}
	return extensiontopology.InterpretCarrierSource(key)
}

func ResolveSourceIdentity(interpreted extensiontopology.CarrierSource, context extensiontopology.LocalSourceContext) (SourceIdentity, error) {
	switch interpreted.Class() {
	case extensiontopology.CarrierSourceNPM:
		return SourceIdentity{kind: sourceKindNPM, key: interpreted.Identity()}, nil
	case extensiontopology.CarrierSourceGit:
		return SourceIdentity{kind: sourceKindGit, key: interpreted.Identity()}, nil
	case extensiontopology.CarrierSourceLocal:
	default:
		return SourceIdentity{}, fmt.Errorf("unsupported Pi package source class %q", interpreted.Class())
	}
	identity, err := interpreted.ResolveLocal(context)
	if err != nil {
		return SourceIdentity{}, err
	}
	return SourceIdentity{kind: sourceKindLocal, key: identity.Path()}, nil
}
