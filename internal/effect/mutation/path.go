package mutation

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/isty2e/daem/internal/assurance/pathauthority"
	"github.com/isty2e/daem/internal/effect/mutation/rootedpath"
)

type pathCaseSemantics uint8

const (
	pathCaseSensitive pathCaseSemantics = iota + 1
	pathCaseInsensitive
)

func (semantics pathCaseSemantics) validate() error {
	switch semantics {
	case pathCaseSensitive, pathCaseInsensitive:
		return nil
	default:
		return fmt.Errorf("unsupported path case semantics %d", semantics)
	}
}

func (semantics pathCaseSemantics) canonicalComponent(spelling string) (string, error) {
	if err := semantics.validate(); err != nil {
		return "", err
	}
	if spelling == "" || spelling == "." || spelling == ".." ||
		strings.ContainsRune(spelling, filepath.Separator) {
		return "", fmt.Errorf("invalid observed path component %q", spelling)
	}
	if semantics == pathCaseInsensitive {
		return strings.ToLower(spelling), nil
	}
	return spelling, nil
}

type observedPathComponent struct {
	spelling           string
	caseMode           pathCaseSemantics
	comparisonSpelling string
}

type pathSemanticsWitness string

func newPathSemanticsWitness(platform string, components []observedPathComponent) (pathSemanticsWitness, error) {
	if platform == "" {
		return "", fmt.Errorf("path semantics witness platform is required")
	}
	if slices.ContainsFunc(components, func(component observedPathComponent) bool { return component.comparisonSpelling != "" }) {
		if platform != "darwin-case-v1" {
			return "", fmt.Errorf("native comparison spelling requires Darwin semantics")
		}
		platform = "darwin-case-v2"
	}
	var builder strings.Builder
	builder.WriteString(platform)
	builder.WriteByte(':')
	for _, component := range components {
		if err := component.caseMode.validate(); err != nil {
			return "", err
		}
		if component.comparisonSpelling != "" {
			if component.caseMode != pathCaseInsensitive || component.comparisonSpelling != component.spelling {
				return "", fmt.Errorf("native comparison spelling must retain its insensitive entry")
			}
			builder.WriteByte('u')
			continue
		}
		switch component.caseMode {
		case pathCaseSensitive:
			builder.WriteByte('s')
		case pathCaseInsensitive:
			builder.WriteByte('i')
		}
	}
	return pathSemanticsWitness(builder.String()), nil
}

type canonicalPath struct {
	keyPath        string
	accessPath     string
	witness        pathSemanticsWitness
	existingDepth  int
	provisional    pathauthority.Provisional
	namespaceLease namespaceLeaseIntent
}

type pathSelection struct {
	anchorPath         string
	missingComponents  []string
	finalEntryMayExist bool
}

// CanonicalDirectoryEntryPath returns the physical access path used by a
// directory-entry mutation domain. Ancestor symlinks are resolved while the
// final entry name is retained for no-follow mutation.
func CanonicalDirectoryEntryPath(path string) (string, error) {
	identity, err := canonicalPathIdentity(path, PathEffectDirectoryEntry)
	if err != nil {
		return "", err
	}
	return identity.accessPath, nil
}

// CanonicalReferentPath returns the native access path after resolving the
// complete existing path, retaining an ordinary missing suffix for creation.
// It also reports symlink traversal before platform spelling normalization.
func CanonicalReferentPath(path string) (accessPath string, throughSymlink bool, err error) {
	selection, err := selectPath(path, PathEffectReferent)
	if err != nil {
		return "", false, err
	}
	absolute, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", false, err
	}
	identity, err := canonicalPathIdentityFromSelection(path, selection, PathEffectReferent)
	if err != nil {
		return "", false, err
	}
	return identity.accessPath, selectedAccessPath(selection) != absolute, nil
}

// CanonicalDirectoryEntryPathBounded returns the physical no-follow access
// path while charging every native component and alias expansion. Accepted
// POSIX control-bearing paths use the same bounded traversal.
func CanonicalDirectoryEntryPathBounded(
	path string,
	maximumPhysicalDepth int,
	budget rootedpath.PhysicalTraversalBudget,
) (string, error) {
	identity, err := canonicalDirectoryEntryPathIdentityBounded(path, maximumPhysicalDepth, budget)
	if err != nil {
		return "", err
	}
	return identity.accessPath, nil
}

// ResolveDirectoryEntryPathBounded resolves a physical directory-entry path
// with search-only ancestor authority. It retains no mutation capability; the
// caller separately opens the final entry with the access its operation needs.
func ResolveDirectoryEntryPathBounded(
	path string,
	maximumPhysicalDepth int,
	budget rootedpath.PhysicalTraversalBudget,
) (string, error) {
	absolute := path
	if strings.IndexFunc(path, legacyControlPathRune) >= 0 {
		var err error
		absolute, err = filepath.Abs(filepath.Clean(path))
		if err != nil {
			return "", err
		}
	}
	return rootedpath.ResolveDestinationPathBounded(absolute, maximumPhysicalDepth, budget)
}

func legacyControlPathRune(value rune) bool {
	return value != '\x00' && unicode.IsControl(value)
}

// CanonicalDirectoryEntryKey returns the platform-normalized comparison key
// used by directory-entry mutation domains. A missing normalization-sensitive
// Darwin entry returns a provisional candidate key, not durable authority;
// persistence callers must use ObservePersistedDirectoryEntryAuthority.
func CanonicalDirectoryEntryKey(path string) (string, error) {
	identity, err := canonicalPathIdentity(path, PathEffectDirectoryEntry)
	if err != nil {
		return "", err
	}
	return identity.keyPath, nil
}

// CanonicalDirectoryEntryKeyBounded returns the platform-normalized comparison
// key while charging every physical path observation to one operation budget.
func CanonicalDirectoryEntryKeyBounded(
	path string,
	maximumPhysicalDepth int,
	budget rootedpath.PhysicalTraversalBudget,
) (string, error) {
	identity, err := canonicalDirectoryEntryPathIdentityBounded(path, maximumPhysicalDepth, budget)
	if err != nil {
		return "", err
	}
	return identity.keyPath, nil
}

func canonicalPathIdentity(path string, effect PathEffect) (canonicalPath, error) {
	selection, err := selectPath(path, effect)
	if err != nil {
		return canonicalPath{}, err
	}
	return canonicalPathIdentityFromSelection(path, selection, effect)
}

func canonicalDirectoryEntryPathIdentityBounded(path string, maximumPhysicalDepth int, budget rootedpath.PhysicalTraversalBudget) (canonicalPath, error) {
	selection, err := selectDirectoryEntryPathBounded(path, maximumPhysicalDepth, budget)
	if err != nil {
		return canonicalPath{}, err
	}
	return canonicalPathIdentityFromSelectionBounded(path, selection, PathEffectDirectoryEntry, maximumPhysicalDepth, budget)
}

func canonicalPathIdentityFromSelection(
	path string,
	selection pathSelection,
	effect PathEffect,
) (canonicalPath, error) {
	identity, err := platformCanonicalPath(selection, effect)
	return validateCanonicalPathIdentity(path, identity, err)
}

func canonicalPathIdentityFromSelectionBounded(
	path string,
	selection pathSelection,
	effect PathEffect,
	maximumPhysicalDepth int,
	budget rootedpath.PhysicalTraversalBudget,
) (canonicalPath, error) {
	identity, err := platformCanonicalPathBounded(
		selection,
		effect,
		maximumPhysicalDepth,
		budget,
	)
	return validateCanonicalPathIdentity(path, identity, err)
}

func validateCanonicalPathIdentity(
	path string,
	identity canonicalPath,
	err error,
) (canonicalPath, error) {
	if err != nil {
		return canonicalPath{}, fmt.Errorf("canonicalize mutation path %q: %w", path, err)
	}
	if identity.keyPath == "" || identity.accessPath == "" || identity.witness == "" {
		return canonicalPath{}, fmt.Errorf("canonicalize mutation path %q: platform identity is incomplete", path)
	}
	if !identity.provisional.IsZero() {
		if err := identity.provisional.Validate(); err != nil {
			return canonicalPath{}, fmt.Errorf("canonicalize mutation path %q: %w", path, err)
		}
	}
	if !identity.namespaceLease.isZero() {
		if err := identity.namespaceLease.validate(); err != nil {
			return canonicalPath{}, fmt.Errorf("canonicalize mutation path %q: %w", path, err)
		}
	}
	return identity, nil
}

func selectPath(path string, effect PathEffect) (pathSelection, error) {
	return selectPathWithResolver(path, effect, resolveDeepestExisting)
}

func selectPathWithResolver(
	path string,
	effect PathEffect,
	resolve func(string) (pathSelection, error),
) (pathSelection, error) {
	if err := effect.validate(); err != nil {
		return pathSelection{}, err
	}
	if strings.TrimSpace(path) == "" {
		return pathSelection{}, fmt.Errorf("mutation path is required")
	}
	if strings.ContainsRune(path, '\x00') {
		return pathSelection{}, fmt.Errorf("mutation path contains a NUL byte")
	}
	absolutePath, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return pathSelection{}, fmt.Errorf("resolve mutation path %q: %w", path, err)
	}

	if effect == PathEffectDirectoryEntry && filepath.Dir(absolutePath) != absolutePath {
		parent, err := resolve(filepath.Dir(absolutePath))
		if err != nil {
			if link, ok := err.(danglingLink); ok {
				return pathSelection{}, rootedpath.NewBoundaryFailure(rootedpath.FailureDanglingAncestorSymlink, link.path, "destination ancestor has no referent", err)
			}
			return pathSelection{}, fmt.Errorf("canonicalize mutation path %q: %w", path, err)
		}
		missing := append(slices.Clone(parent.missingComponents), filepath.Base(absolutePath))
		return pathSelection{
			anchorPath:         parent.anchorPath,
			missingComponents:  missing,
			finalEntryMayExist: len(parent.missingComponents) == 0,
		}, nil
	}

	selection, err := resolve(absolutePath)
	if err != nil {
		return pathSelection{}, fmt.Errorf("canonicalize mutation path %q: %w", path, err)
	}
	return selection, nil
}

func selectDirectoryEntryPathBounded(
	path string,
	maximumPhysicalDepth int,
	budget rootedpath.PhysicalTraversalBudget,
) (pathSelection, error) {
	if strings.TrimSpace(path) == "" {
		return pathSelection{}, fmt.Errorf("mutation path is required")
	}
	if strings.ContainsRune(path, '\x00') {
		return pathSelection{}, fmt.Errorf("mutation path contains a NUL byte")
	}
	absolutePath, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return pathSelection{}, fmt.Errorf("resolve mutation path %q: %w", path, err)
	}
	physicalRoot, components, err := rootedpath.ResolveDestinationComponentsBounded(
		absolutePath,
		maximumPhysicalDepth,
		budget,
	)
	if err != nil {
		return pathSelection{}, fmt.Errorf("canonicalize mutation path %q: %w", path, err)
	}
	return pathSelection{
		anchorPath:         physicalRoot,
		missingComponents:  components,
		finalEntryMayExist: len(components) == 1,
	}, nil
}

func admitPlatformPathTraversal(
	path string,
	maximumPhysicalDepth int,
	budget rootedpath.PhysicalTraversalBudget,
) error {
	if budget == nil {
		return fmt.Errorf("physical path traversal budget is required")
	}
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) || clean != path {
		return fmt.Errorf("physical path %q must be absolute and clean", path)
	}
	volumeRoot := filepath.VolumeName(clean) + string(filepath.Separator)
	relative := strings.TrimPrefix(clean, volumeRoot)
	if relative == clean {
		return fmt.Errorf("physical path %q has no rooted prefix", path)
	}
	depth := 0
	if relative != "" {
		depth = len(strings.Split(relative, string(filepath.Separator)))
	}
	if depth > maximumPhysicalDepth {
		return fmt.Errorf(
			"physical path depth %d exceeds maximum %d",
			depth,
			maximumPhysicalDepth,
		)
	}
	return budget.AdmitPathComponents(depth)
}

// A failed referent lookup only identifies a dangling ancestor when
// the caller selected a parent, not the final entry itself.
type danglingLink struct {
	path string
	error
}

func (e danglingLink) Unwrap() error { return e.error }

func resolveDeepestExisting(path string) (pathSelection, error) {
	return resolveDeepestExistingWith(path, filepath.EvalSymlinks, requireDirectoryAncestor)
}

func resolveDeepestExistingWith(
	path string,
	resolveSymlinks func(string) (string, error),
	requireDirectory func(string) error,
) (pathSelection, error) {
	candidate := filepath.Clean(path)
	missing := make([]string, 0)
	for {
		entry, err := os.Lstat(candidate)
		if err == nil {
			resolved, err := resolveSymlinks(candidate)
			if err != nil {
				if entry.Mode()&os.ModeSymlink != 0 && os.IsNotExist(err) {
					return pathSelection{}, danglingLink{candidate, err}
				}
				return pathSelection{}, err
			}
			if len(missing) != 0 {
				if err := requireDirectory(resolved); err != nil {
					return pathSelection{}, err
				}
			}
			for left, right := 0, len(missing)-1; left < right; left, right = left+1, right-1 {
				missing[left], missing[right] = missing[right], missing[left]
			}
			return pathSelection{
				anchorPath:        filepath.Clean(resolved),
				missingComponents: missing,
			}, nil
		}
		if !os.IsNotExist(err) {
			return pathSelection{}, err
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			return pathSelection{}, fmt.Errorf("no existing ancestor for %q", path)
		}
		missing = append(missing, filepath.Base(candidate))
		candidate = parent
	}
}

func requireDirectoryAncestor(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("existing ancestor %q is not a directory", path)
	}
	return nil
}

func selectedAccessPath(selection pathSelection) string {
	path, suffix := selection.anchorPath, selection.missingComponents
	if len(suffix) == 0 {
		return filepath.Clean(path)
	}
	if filepath.Separator == '/' && filepath.IsAbs(path) {
		if len(suffix) == 1 {
			return filepath.Join(path, suffix[0])
		}
		parts := make([]string, len(suffix)+1)
		parts[0] = path
		copy(parts[1:], suffix)
		return filepath.Join(parts...)
	}

	for _, component := range suffix {
		path = filepath.Join(path, component)
	}
	return filepath.Clean(path)
}

func canonicalObservedPath(
	root string,
	components []observedPathComponent,
	platform string,
) (canonicalPath, error) {
	if root == "" || !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return canonicalPath{}, fmt.Errorf("observed path root %q must be absolute and clean", root)
	}
	accessPath := root
	keyPath := root
	for _, component := range components {
		canonical, err := component.caseMode.canonicalComponent(component.spelling)
		if err != nil {
			return canonicalPath{}, err
		}
		if component.comparisonSpelling != "" {
			canonical = component.comparisonSpelling
		}
		accessPath = filepath.Join(accessPath, component.spelling)
		keyPath = filepath.Join(keyPath, canonical)
	}
	witness, err := newPathSemanticsWitness(platform, components)
	if err != nil {
		return canonicalPath{}, err
	}
	return canonicalPath{
		keyPath:    filepath.Clean(keyPath),
		accessPath: filepath.Clean(accessPath),
		witness:    witness,
	}, nil
}

func pathContains(parent string, child string) bool {
	relative, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}
