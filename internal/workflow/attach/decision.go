package attach

import (
	"errors"
	"slices"

	durablecarrier "github.com/isty2e/daem/internal/assurance/durable/carrier"
	"github.com/isty2e/daem/internal/assurance/observe/codexplugin"
	relationobserve "github.com/isty2e/daem/internal/assurance/observe/relation"
	"github.com/isty2e/daem/internal/assurance/pathauthority"
)

type Request struct {
	ManifestPath string
	OriginalHome string
	IDs          []string
}

type Row struct {
	ID           string
	Plugin       string
	RecordedHome string
	Observation  relationobserve.CorrelationState
	Decision     Decision
	Detail       string
}

type Decision string

const (
	RecordHome      Decision = "record_home"
	AlreadyAtHome   Decision = "already_attached"
	DifferentHome   Decision = "different_home"
	UnfinishedWork  Decision = "unfinished_work"
	NoExactEvidence Decision = "no_exact_evidence"
)

type Disclosure struct {
	ManifestPath string
	OriginalHome string
	ObservedHome string
	Rows         []Row
}

func (disclosure Disclosure) Eligible() bool {
	return len(disclosure.Rows) != 0 && !slices.ContainsFunc(disclosure.Rows, func(row Row) bool {
		return row.Decision != RecordHome && row.Decision != AlreadyAtHome
	})
}

func (disclosure Disclosure) AttachCount() int {
	count := 0
	for _, row := range disclosure.Rows {
		if row.Decision == RecordHome {
			count++
		}
	}
	return count
}

func (prepared Prepared) Disclosure() Disclosure {
	rows := make([]Row, 0, len(prepared.baseline.records))
	for _, record := range prepared.baseline.records {
		rows = append(rows, record.row)
	}
	return Disclosure{
		ManifestPath: prepared.paths.ManifestPath,
		OriginalHome: prepared.original.Locator(),
		ObservedHome: prepared.baseline.home.Locator(),
		Rows:         rows,
	}
}

func assessClaim(
	claim durablecarrier.ManagedCarrierClaim,
	unfinished unfinishedWork,
	home pathauthority.Reference,
	observation codexplugin.SelectedConfigObservation,
	observationErr error,
) (Row, error) {
	identity := claim.Identity()
	row := Row{
		ID:           identity.RelationSubject().Key(),
		Plugin:       identity.Carrier().Source().Ref(),
		RecordedHome: claim.CodexHome().Locator(),
	}
	if observationErr == nil {
		key, err := relationobserve.NewCorrelationKey(identity.RelationSubject(), identity.ExpectedRelation())
		if err != nil {
			return row, err
		}
		var relation relationobserve.CorrelationResult
		relation, observationErr = observation.Correlate(key)
		row.Observation = relation.State()
	}
	if observationErr != nil {
		var unavailable codexplugin.InventoryUnavailable
		if !errors.As(observationErr, &unavailable) {
			return row, observationErr
		}
		row.Observation = relationobserve.StateUnavailableEvidence
		row.Detail = observationErr.Error()
	}

	switch {
	case claim.QualifiesAt(home):
		row.Decision = AlreadyAtHome
	case !claim.CodexHome().IsZero() && !home.IsZero():
		row.Decision = DifferentHome
	case !claim.CodexHome().IsZero() || row.Observation == relationobserve.StateUnavailableEvidence:
		row.Decision = NoExactEvidence
	case unfinished.overlaps(identity):
		row.Decision = UnfinishedWork
	case row.Observation != relationobserve.StateExactCorrelation:
		row.Decision = NoExactEvidence
	default:
		row.Decision = RecordHome
	}
	return row, nil
}
