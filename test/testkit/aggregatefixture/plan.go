package aggregatefixture

import (
	"github.com/isty2e/daem/internal/assurance/observe"
	"github.com/isty2e/daem/internal/reconcile"
	"github.com/isty2e/daem/internal/reconcile/build/projection"
)

type Plan struct {
	projection.DocumentBinding
	Evidence               []observe.AggregateEvidence
	ManageUnmanagedMatches bool
}

func (p Plan) Assess() ([]reconcile.AggregateDecision, error) {
	layout, err := p.Bind()
	if err != nil {
		return nil, err
	}
	reads := projection.DocumentEvidence{Evidence: p.Evidence, Settings: p.Settings, Codecs: p.Codecs}
	return reads.Assess(layout, p.ManageUnmanagedMatches, nil)
}
