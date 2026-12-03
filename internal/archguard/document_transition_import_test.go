package archguard

import "testing"

func TestDocumentTransitionLeavesMechanismsAtCompositionBoundary(t *testing.T) {
	const parser = "example.com/project/internal/encoding/configdocument"
	const codec = "example.com/project/internal/realization/aggregate/codec/native"
	const decisions = "internal/reconcile/build/documenttransition"

	for _, dep := range []string{parser, codec} {
		findings := analyzeImports(decisions, []string{dep})
		if len(findings) != 1 || findings[0].PackagePath != decisions {
			t.Fatalf("decision package admitted %q: %s", dep, FormatReport(findings))
		}
	}
	for _, edge := range []struct{ subject, dependency string }{
		{decisions, "example.com/project/internal/realization/aggregate"},
		{"internal/workflow/readiness", parser},
		{"internal/workflow/nativeconfig", codec},
	} {
		findings := analyzeImports(edge.subject, []string{edge.dependency})
		if len(findings) != 0 {
			t.Fatalf("rejected admitted edge %s -> %s: %s", edge.subject, edge.dependency, FormatReport(findings))
		}
	}
}
