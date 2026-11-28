package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	clipresent "github.com/isty2e/daem/internal/cli/present"
	"github.com/isty2e/daem/test/testkit/clijson"
)

func TestApplyJSONPreparationFailureReturnsOnlyCommonError(t *testing.T) {
	for _, test := range []struct {
		name    string
		mode    string
		blocked bool
	}{
		{name: "preview", mode: "--dry-run"},
		{name: "write preflight", mode: "--yes"},
		{name: "blocked write", mode: "--yes", blocked: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := isolatedApplyAuthorityRoot(t)
			manifest, _, _ := writeApplyConfirmationFixture(t, root)
			destination := filepath.Join(root, "AGENTS.md")
			if test.blocked {
				writeApplyConfirmationFile(t, root, "AGENTS.md", "unmanaged instructions\n")
			}
			calls := 0
			failPreparation := func(output io.Writer) error {
				calls++
				_, _ = io.WriteString(output, `{"unfinished":`)
				return errors.New("JSON preparation failed")
			}
			renderers := applyJSONRenderers{
				plan: func(output io.Writer, input clipresent.PlanJSONInput) error {
					if input.Reconciliation.ProjectionDecisionCount() != 1 || input.Reconciliation.HasErrors() {
						t.Fatal("fixture did not produce a valid preview of the pending write")
					}
					return failPreparation(output)
				},
				result: func(output io.Writer, input clipresent.ApplyResultJSONInput) error {
					if input.Reconciliation.ProjectionDecisionCount() != 1 || (input.Failure != nil) != test.blocked || input.ExecutionAttempted {
						t.Fatal("fixture did not reach the expected pre-execution result")
					}
					return failPreparation(output)
				},
			}

			var stdout, stderr bytes.Buffer
			invocation := prepareApplyInvocation([]string{test.mode, "--json", "--manifest", manifest}, &stdout, &stderr, commandOptions{context: t.Context()}, renderers)
			if code := invocation.execute(); code != 1 || calls != 1 || stderr.Len() != 0 {
				t.Fatalf("code=%d render calls=%d stdout=%q stderr=%q", code, calls, &stdout, &stderr)
			}
			clijson.DecodeFailure(t, stdout.String(), "apply", "operation")
			assertCLIPathMissing(t, filepath.Join(root, ".daem"))
			if test.blocked {
				assertApplyConfirmationFileContent(t, destination, "unmanaged instructions\n")
			} else {
				assertCLIPathMissing(t, destination)
			}
		})
	}
}

func TestApplyJSONPreparationFailureAfterEnteringExecutionDoesNotReplaceResult(t *testing.T) {
	root := isolatedApplyAuthorityRoot(t)
	manifest, _, _ := writeApplyConfirmationFixture(t, root)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	calls := 0
	renderers := applyJSONRenderers{result: func(output io.Writer, input clipresent.ApplyResultJSONInput) error {
		calls++
		if calls == 1 {
			err := clipresent.PrintApplyResultJSON(output, input)
			cancel()
			return err
		}
		if input.Failure == nil || input.ExecutionAttempted {
			t.Fatal("expected execution to return a cancellation before attempting effects")
		}
		return errors.New("JSON preparation failed")
	}}

	var stdout, stderr bytes.Buffer
	invocation := prepareApplyInvocation([]string{"--yes", "--json", "--manifest", manifest}, &stdout, &stderr, commandOptions{context: ctx}, renderers)
	if code := invocation.execute(); code != 1 || calls != 2 || stdout.Len() != 0 || strings.Count(stderr.String(), "\n") != 1 {
		t.Fatalf("code=%d render calls=%d stdout=%q stderr=%q", code, calls, &stdout, &stderr)
	}
	assertCLIPathMissing(t, filepath.Join(root, "AGENTS.md"))
	assertCLIPathMissing(t, filepath.Join(root, ".daem"))
}

func TestApplyJSONDeliveryFailureDoesNotReplaceAttemptedDocument(t *testing.T) {
	for _, test := range []struct {
		mode   string
		accept int
	}{
		{mode: "--dry-run", accept: 0},
		{mode: "--yes", accept: 16},
	} {
		t.Run(test.mode, func(t *testing.T) {
			root := isolatedApplyAuthorityRoot(t)
			manifest, _, _ := writeApplyConfirmationFixture(t, root)
			stdout := &interruptedApplyJSONWriter{accept: test.accept}
			var stderr bytes.Buffer
			args := []string{"apply", test.mode, "--json", "--manifest", manifest}

			var code int
			if test.mode == "--dry-run" {
				// The outer output guard would hide a second delivery attempt.
				code = prepareInvocation(args, stdout, &stderr, commandOptions{context: t.Context()}).execute()
			} else {
				code = RunWithOptions(args, RunOptions{Context: t.Context(), Stdout: stdout, Stderr: &stderr})
			}
			if code != 1 || stdout.calls != 1 || strings.Count(stderr.String(), "\n") != 1 || strings.Contains(stderr.String(), "private writer detail") {
				t.Fatalf("code=%d writes=%d stderr=%q", code, stdout.calls, &stderr)
			}
			if test.mode == "--dry-run" {
				clijson.DecodePlan(t, stdout.attempted)
				assertCLIPathMissing(t, filepath.Join(root, "AGENTS.md"))
			} else {
				clijson.DecodeApplyResult(t, stdout.attempted)
				assertApplyConfirmationFileContent(t, filepath.Join(root, "AGENTS.md"), "shared instructions\n")
			}
		})
	}
}

type interruptedApplyJSONWriter struct {
	accept    int
	calls     int
	attempted []byte
}

func (writer *interruptedApplyJSONWriter) Write(content []byte) (int, error) {
	writer.calls++
	writer.attempted = bytes.Clone(content)
	if writer.accept == 0 {
		return 0, errors.New("private writer detail")
	}
	return min(writer.accept, len(content)), nil
}
