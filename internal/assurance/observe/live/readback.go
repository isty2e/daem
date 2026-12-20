package live

import (
	"fmt"

	"github.com/isty2e/daem/internal/output"
	"github.com/isty2e/daem/internal/output/hostpath"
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
	Resolver      hostpath.Resolver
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

// FileReadback can recheck only the destination that supplied this view.
type FileReadback struct {
	destination output.Destination
	view        access.View
	resolver    hostpath.Resolver
}

func (reads *Readbacks) BindFile(subject topology.SubjectID, destination output.Destination) *FileReadback {
	view, ok := reads.views[observedEntry{subject, destination}]
	if !ok {
		return nil
	}
	return &FileReadback{destination: destination, view: view, resolver: reads.Resolver}
}

func (file *FileReadback) Open() (access.View, error) {
	if file == nil {
		return access.View{}, fmt.Errorf("no observed content at destination")
	}
	path, err := file.resolver.Resolve(file.destination)
	if err != nil {
		return access.View{}, err
	}
	now, err := access.OpenView(path)
	if err != nil {
		return access.View{}, err
	}
	if file.view != now {
		return access.View{}, fmt.Errorf("selected path changed after observation")
	}
	return file.view, nil
}
