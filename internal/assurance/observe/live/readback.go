package live

import (
	"fmt"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/topology"
)

type observedEntry struct {
	subject     topology.SubjectID
	destination output.Destination
}

// Readbacks retains no open descriptors or file bodies. Each view is bound to
// the path witness from the same observation that produced the reported hash.
type Readbacks struct {
	MemberDigests *artifact.MemberDigests
	views         map[observedEntry]access.View
}

func (reads *Readbacks) remember(request ManagedPathRequest, view access.View) {
	if reads == nil {
		return
	}
	if reads.views == nil {
		reads.views = make(map[observedEntry]access.View)
	}
	reads.views[observedEntry{request.Subject, request.Destination}] = view
}

func (reads *Readbacks) ObservedView(subject topology.SubjectID, destination output.Destination, resolver DestinationResolver) (access.View, error) {
	if reads == nil {
		return access.View{}, fmt.Errorf("no readback requested")
	}
	view, ok := reads.views[observedEntry{subject, destination}]
	if !ok {
		return access.View{}, fmt.Errorf("no observed content at destination")
	}
	path, err := resolver(destination)
	if err != nil {
		return access.View{}, err
	}
	now, err := access.OpenView(path)
	if err != nil {
		return access.View{}, err
	}
	if view != now {
		return access.View{}, fmt.Errorf("selected path changed after observation")
	}
	return view, nil
}
