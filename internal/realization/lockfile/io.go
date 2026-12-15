package lockfile

import (
	"context"
	"errors"
	"fmt"

	"github.com/isty2e/daem/internal/declarationartifact"
	"github.com/isty2e/daem/internal/encoding/toml"
	tomlfields "github.com/isty2e/daem/internal/encoding/toml/fields"
	"github.com/isty2e/daem/internal/realization/aggregate"
	"github.com/isty2e/daem/internal/realization/lock"
)

// Lockfiles are collection-dense and can legitimately approach the
// selected-skill ceiling. Capacity follows observed structure rather than raw
// bytes so comments, formatting, and primitive payload length cannot expand
// the amount of container or path material admitted before decoding.
const (
	minimumRegenerableVersion                int64 = 3
	lockfileVersion7                         int64 = 7
	currentLockfileVersion                   int64 = lock.CurrentVersion
	readsV7Grammar                                 = currentLockfileVersion == 8
	lockfileStructuralUnitsPerExtraContainer       = 24
	lockfilePathWorkPerStructuralUnit              = 3
	lockfileContextCheckInterval                   = 4096
)

func lockfileStructureLimits(structuralUnits int) tomlsyntax.Limits {
	limits := tomlsyntax.StandardLimits()
	limits.MaximumContainers += structuralUnits / lockfileStructuralUnitsPerExtraContainer
	if structuralUnits%lockfileStructuralUnitsPerExtraContainer != 0 {
		limits.MaximumContainers++
	}
	limits.MaximumWork += structuralUnits
	limits.MaximumPathWork += lockfilePathWorkPerStructuralUnit * structuralUnits
	return limits
}

func admitLockfileStructure(ctx context.Context, content []byte) error {
	maximumLimits := lockfileStructureLimits(int(declarationartifact.MaximumBytes))
	usage, err := tomlsyntax.AdmitWithUsage(ctx, content, maximumLimits)
	if err != nil {
		return err
	}
	return usage.Validate(lockfileStructureLimits(usage.StructuralUnits()))
}

// UnsupportedVersionError reports a lock schema that this reader cannot use.
type UnsupportedVersionError struct {
	Found     int64
	Supported int64
}

func (err UnsupportedVersionError) Error() string {
	if err.RelockSupported() {
		return fmt.Sprintf(
			"unsupported lockfile version %d; run daem lock to regenerate schema version %d",
			err.Found,
			err.Supported,
		)
	}
	if err.Found > err.Supported {
		return fmt.Sprintf(
			"unsupported lockfile version %d; lockfile was written by a newer daem (supported schema version %d)",
			err.Found,
			err.Supported,
		)
	}
	return fmt.Sprintf("unsupported lockfile version %d", err.Found)
}

// BoundedErrorEvidence returns the version-policy diagnostic without reading
// lockfile content.
func (err UnsupportedVersionError) BoundedErrorEvidence(maximumRunes int) (string, bool) {
	if maximumRunes <= 0 {
		return "", true
	}
	evidence := err.Error()
	if len(evidence) <= maximumRunes {
		return evidence, false
	}
	return evidence[:maximumRunes], true
}

// RelockSupported reports whether the lock workflow may replace this exact
// prior schema without interpreting its contents.
func (err UnsupportedVersionError) RelockSupported() bool {
	return err.Supported == currentLockfileVersion &&
		err.Found >= minimumRegenerableVersion &&
		err.Found <= lockfileVersion6
}

// A schema 7 snapshot uses the same subject and order grammar as schema 8,
// but cannot carry inactive members. Both require strict replacement checks.
func usesSnapshotGrammar(version int64) bool {
	return version == currentLockfileVersion || version == lockfileVersion7 && readsV7Grammar
}

// ErrDamagedCurrent identifies malformed TOML behind a schema 7 or 8
// envelope. Only the standalone lock workflow may rebuild it.
var ErrDamagedCurrent = errors.New("damaged current lockfile TOML")

// Load reads a supported plan without rewriting the lockfile.
func Load(ctx context.Context, path string) (lock.File, error) {
	content, err := declarationartifact.Read(ctx, path)
	if err != nil {
		return lock.File{}, err
	}
	return loadContent(ctx, content)
}

// DecodeForRelock decodes the previous lock for standalone lock generation.
// It distinguishes damaged schema 7 or 8 TOML from an unreadable or unsupported lock.
func DecodeForRelock(ctx context.Context, content []byte) (lock.File, error) {
	return decodeContent(ctx, content, readForRelock)
}

// DecodeForDiscovery reads an input for the staged generator. Ordinary plan,
// replacement and relock readers retain their existing version policy.
func DecodeForDiscovery(ctx context.Context, content []byte) (lock.File, error) {
	return decodeContent(ctx, content, readForDiscovery)
}

func loadContentWithCatalog(ctx context.Context, content []byte, contributions aggregate.ContributionCatalog) (lock.File, error) {
	version, err := lockfileVersion(ctx, content)
	if err != nil {
		return lock.File{}, err
	}
	if !usesSnapshotGrammar(version) {
		return lock.File{}, UnsupportedVersionError{Found: version, Supported: lock.CurrentVersion}
	}
	return loadSnapshotContentWithCatalog(ctx, content, contributions, false)
}

// ReadReplacementContent reads exact lockfile bytes and verifies that the
// authoring workflow may replace them without interpreting unsupported state.
func ReadReplacementContent(ctx context.Context, path string) ([]byte, error) {
	content, err := declarationartifact.Read(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := validateReplacementContent(ctx, content); err != nil {
		return nil, err
	}
	return content, nil
}

// validateReplacementContent verifies that existing lockfile bytes may be
// replaced by a newly generated lockfile. Schemas 3–6 are opaque here;
// schema 7 and current snapshots must pass strict decoding.
func validateReplacementContent(ctx context.Context, content []byte) error {
	version, err := lockfileVersion(ctx, content)
	if err != nil {
		return err
	}
	if usesSnapshotGrammar(version) {
		_, err := loadCurrentContent(ctx, content, false)
		return err
	}
	versionErr := UnsupportedVersionError{Found: version, Supported: currentLockfileVersion}
	if versionErr.RelockSupported() {
		return nil
	}
	return versionErr
}

func loadContent(ctx context.Context, content []byte) (lock.File, error) {
	return decodeContent(ctx, content, readLockedPlan)
}

type lockfileReadPurpose uint8

const (
	readLockedPlan lockfileReadPurpose = iota
	readForRelock
	readForDiscovery
)

func decodeContent(ctx context.Context, content []byte, purpose lockfileReadPurpose) (lock.File, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	version, err := lockfileVersion(ctx, content)
	if err != nil {
		return lock.File{}, err
	}
	// Schema 6 translates through the schema 7 subject and order grammar.
	if version == lockfileVersion6 && readsV7Grammar && purpose != readForRelock {
		return loadV6Content(ctx, content)
	}
	if !usesSnapshotGrammar(version) && !(purpose == readForDiscovery && version == lock.DiscoveryVersion) {
		return lock.File{}, UnsupportedVersionError{
			Found:     version,
			Supported: currentLockfileVersion,
		}
	}
	return loadCurrentContent(ctx, content, purpose == readForRelock)
}

func lockfileVersion(ctx context.Context, content []byte) (int64, error) {
	if err := declarationartifact.Admit(content); err != nil {
		return 0, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := tomlsyntax.ValidateUTF8(ctx, content); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return 0, err
		}
		return 0, fmt.Errorf("lockfile is not valid UTF-8")
	}
	envelope, err := firstSignificantTOMLLine(ctx, content)
	if err != nil {
		return 0, err
	}
	if len(envelope) == 0 {
		return 0, fmt.Errorf("lockfile version envelope is required")
	}
	if err := tomlsyntax.Admit(ctx, envelope, tomlsyntax.StandardLimits()); err != nil {
		return 0, err
	}
	var header versionEnvelopeDTO
	metadata, err := tomlfields.DecodeAdmitted(ctx, envelope, &header)
	if err != nil {
		return 0, err
	}
	if len(metadata.Undecoded()) != 0 || header.Version <= 0 {
		return 0, fmt.Errorf("lockfile must begin with a version = N envelope")
	}
	return header.Version, nil
}

func firstSignificantTOMLLine(ctx context.Context, content []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	index := 0
	if len(content) >= 3 && content[0] == 0xef && content[1] == 0xbb && content[2] == 0xbf {
		index = 3
	}
	cancelAt := index
	checkContext := func(position int) error {
		if position-cancelAt < lockfileContextCheckInterval {
			return nil
		}
		cancelAt = position
		return ctx.Err()
	}

	for index < len(content) {
		first := -1
		last := -1
		lineEnd := index
		for lineEnd < len(content) && content[lineEnd] != '\n' {
			if !isTOMLLineWhitespace(content[lineEnd]) {
				if first < 0 {
					first = lineEnd
				}
				last = lineEnd + 1
			}
			lineEnd++
			if err := checkContext(lineEnd); err != nil {
				return nil, err
			}
		}
		if first >= 0 && content[first] != '#' {
			return content[first:last], nil
		}
		index = lineEnd
		if index < len(content) {
			index++
			if err := checkContext(index); err != nil {
				return nil, err
			}
		}
	}
	return nil, ctx.Err()
}

func isTOMLLineWhitespace(value byte) bool {
	return value == ' ' || value == '\t' || value == '\r'
}

func loadCurrentContent(ctx context.Context, content []byte, inspectDamage bool) (lock.File, error) {
	contributions, err := currentContributions(ctx)
	if err != nil {
		return lock.File{}, err
	}
	return loadSnapshotContentWithCatalog(ctx, content, contributions, inspectDamage)
}

func loadSnapshotContentWithCatalog(ctx context.Context, content []byte, contributions aggregate.ContributionCatalog, inspectDamage bool) (lock.File, error) {
	if err := admitLockfileStructure(ctx, content); err != nil {
		if inspectDamage && errors.Is(err, tomlsyntax.ErrMalformed) {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return lock.File{}, ctxErr
			}
			return lock.File{}, fmt.Errorf("%w: %w", ErrDamagedCurrent, err)
		}
		return lock.File{}, err
	}

	dto, err := decodeLockfileDTO[fileDTO](ctx, content)
	if err != nil {
		if inspectDamage {
			err = classifyLockfileWireFailure(ctx, content, err)
		}
		return lock.File{}, err
	}
	return validatedSnapshotFromDTO(ctx, dto, contributions)
}

func validatedSnapshotFromDTO(ctx context.Context, dto fileDTO, contributions aggregate.ContributionCatalog) (lock.File, error) {
	if dto.Version == lockfileVersion7 {
		if dto.Locked.InactiveSkills != nil {
			return lock.File{}, fmt.Errorf("schema 7 cannot contain locked.inactive_skill")
		}
		dto.Version = currentLockfileVersion
	}
	file, err := snapshotFromDTO(dto)
	if err != nil {
		return lock.File{}, err
	}
	if err := lock.Validate(file); err != nil {
		return lock.File{}, err
	}
	if err := validateConcreteAggregateContributions(file, contributions); err != nil {
		return lock.File{}, err
	}
	if err := validateCanonicalDTO(dto, file); err != nil {
		return lock.File{}, err
	}
	if err := ctx.Err(); err != nil {
		return lock.File{}, err
	}
	return file, nil
}

func decodeLockfileDTO[DTO fileDTO | v6FileDTO](ctx context.Context, content []byte) (DTO, error) {
	var zero DTO
	var header versionEnvelopeDTO
	headerMetadata, err := tomlfields.DecodeAdmitted(ctx, content, &header)
	if err != nil {
		return zero, err
	}
	if err := validateLockedShapes(&headerMetadata); err != nil {
		return zero, err
	}

	var dto DTO
	metadata, err := tomlfields.DecodeAdmitted(ctx, content, &dto)
	if err != nil {
		return zero, err
	}
	if undecoded := metadata.Undecoded(); len(undecoded) > 0 {
		return zero, fmt.Errorf("unknown lockfile key %q", undecoded[0].String())
	}
	return dto, nil
}

func classifyLockfileWireFailure(ctx context.Context, content []byte, wireErr error) error {
	switch {
	case errors.Is(wireErr, context.Canceled), errors.Is(wireErr, context.DeadlineExceeded), tomlsyntax.IsStructureLimit(wireErr):
		return wireErr
	}

	err := tomlsyntax.ValidateAdmittedSyntax(ctx, content)
	if errors.Is(err, tomlsyntax.ErrMalformed) {
		return fmt.Errorf("%w: %w", ErrDamagedCurrent, wireErr)
	}
	if err != nil {
		return err
	}
	return wireErr
}

// Marshal renders the lockfile as TOML.
func Marshal(file lock.File) ([]byte, error) {
	return MarshalContext(context.Background(), file)
}

// MarshalContext renders the current lock schema with cancelable value validation.
func MarshalContext(ctx context.Context, file lock.File) ([]byte, error) {
	if err := lock.Validate(file); err != nil {
		return nil, err
	}
	contributions, err := currentContributions(ctx)
	if err != nil {
		return nil, err
	}
	return marshalValidatedWithCatalog(ctx, file, contributions)
}

func marshalValidatedWithCatalog(ctx context.Context, file lock.File, contributions aggregate.ContributionCatalog) ([]byte, error) {
	if ctx == nil {
		return nil, fmt.Errorf("lockfile encoding context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateConcreteAggregateContributions(file, contributions); err != nil {
		return nil, err
	}

	output := declarationartifact.NewOutputBuffer()
	dto, err := dtoFromSnapshot(file)
	if err != nil {
		return nil, err
	}
	if err := tomlsyntax.Encode(&output, dto); err != nil {
		return nil, err
	}
	content := output.Bytes()
	if err := admitLockfileStructure(ctx, content); err != nil {
		return nil, fmt.Errorf("lockfile TOML structure: %w", err)
	}
	return content, nil
}

func validateConcreteAggregateContributions(file lock.File, codecs aggregate.ContributionCatalog) error {
	items := make([]aggregate.SubjectContribution, 0)
	firstSubjectIndexByAddress := make(map[aggregate.ProjectionAddress]int)
	for index, contract := range file.Locked.Subjects() {
		contribution, present, err := contract.ManagedAggregateContribution()
		if err != nil {
			return fmt.Errorf("locked subject[%d] aggregate contribution: %w", index, err)
		}
		if !present {
			continue
		}
		address := contribution.Contribution().Address()
		if _, exists := firstSubjectIndexByAddress[address]; !exists {
			firstSubjectIndexByAddress[address] = index
		}
		items = append(items, contribution)
	}
	sets, err := aggregate.PartitionContributionSets(items)
	if err != nil {
		return fmt.Errorf("locked aggregate contributions: %w", err)
	}
	for _, set := range sets {
		firstSubjectIndex := firstSubjectIndexByAddress[set.Address()]
		if err := codecs.ValidateContributionSet(set); err != nil {
			return fmt.Errorf(
				"locked subject[%d] aggregate contribution set: %w",
				firstSubjectIndex,
				err,
			)
		}
	}
	return nil
}
