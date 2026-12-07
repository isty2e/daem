package clipresent

import (
	"fmt"
	"io"
	"strings"

	"github.com/isty2e/daem/internal/target"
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
