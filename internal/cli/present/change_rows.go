package clipresent

import (
	"fmt"
	"io"
	"strings"

	"github.com/isty2e/daem/internal/target"
	"github.com/isty2e/daem/internal/topology"
)

func printChangeRow(output io.Writer, verb, name, location string) {
	fmt.Fprintf(output, "  %-19s %s", verb, Escape(name))
	if location != "" {
		fmt.Fprintf(output, "  %s", Escape(location))
	}
	fmt.Fprintln(output)
}

func changeLocation(consumers []target.Target, scope target.Scope) string {
	if len(consumers) == 0 {
		return string(scope)
	}
	names := strings.Join(targetStrings(consumers), ", ")
	if scope == "" {
		return names
	}
	return names + " (" + string(scope) + ")"
}

func (reference humanResourceReference) displayName() string {
	if reference.resource != "" {
		return reference.resource
	}
	return "subject=" + reference.subject
}

func printResourceLocation(output io.Writer, name string, consumers []target.Target, scope target.Scope) {
	fmt.Fprint(output, "  "+Escape(name))
	if location := changeLocation(consumers, scope); location != "" {
		fmt.Fprint(output, "  "+Escape(location))
	}
	fmt.Fprintln(output)
}

func printTargetLocation(output io.Writer, name string, consumer target.Target, scope target.Scope) {
	var consumers []target.Target
	if consumer != "" {
		consumers = []target.Target{consumer}
	}
	printResourceLocation(output, name, consumers, scope)
}

func projectionHumanReference(subject topology.SubjectID) humanResourceReference {
	label, name := projectionIdentityLabel(subject)
	if label != "resource" {
		return humanResourceReference{subject: identityDisclosureFor(name).Value()}
	}
	return humanResourceReference{resource: name, subject: identityDisclosureFor(displaySubjectID(subject)).Value()}
}
