package cli

import (
	"io"

	clipresent "github.com/isty2e/daem/internal/cli/present"
)

// preparedInvocation retains invocation-local metadata and a resolved output
// request before workspace runtime preflight. Its execute closure owns all later effects.
type preparedInvocation struct {
	response *commandResponse
	execute  func() int
}

func prepareInvocation(args []string, stdout, stderr io.Writer, options commandOptions) *preparedInvocation {
	switch args[0] {
	case "attach":
		if len(args) > 1 && args[1] == "extension" {
			return prepareAttachExtensionInvocation(args[2:], stdout, stderr, options)
		}
		return nil
	case "add":
		if len(args) > 1 {
			return prepareAddInvocation(options.context, args[1], args[2:], stdout, stderr)
		}
		return nil
	case "remove":
		if len(args) > 1 {
			return prepareRemoveInvocation(options.context, args[1], args[2:], stdout, stderr)
		}
		return nil
	case "replace":
		if len(args) > 1 && args[1] == agentConfigSubject {
			return prepareReplaceAgentConfigInvocation(args[2:], stdout, stderr, options)
		}
		return nil
	case "unmanage":
		if len(args) > 1 && args[1] == agentConfigSubject {
			return prepareUnmanageAgentConfigInvocation(options.context, args[2:], stdout, stderr)
		}
		if len(args) > 1 && args[1] == "extension" {
			return prepareUnmanageExtensionInvocation(options.context, args[2:], stdout, stderr)
		}
		return nil
	case "status":
		return prepareStatusInvocation(args[1:], stdout, stderr, options)
	case "lock":
		return prepareLockInvocation(args[1:], stdout, stderr, options)
	case "update", "outdated":
		return prepareSourceUpdateInvocation(args[0], args[1:], stdout, stderr, options)
	case "init":
		return prepareInitInvocation(args[1:], stdout, stderr, options)
	case "doctor":
		return prepareDoctorInvocation(args[1:], stdout, stderr, options)
	case "import":
		return prepareImportInvocation(args[1:], stdout, stderr, options)
	case "recover":
		return prepareRecoverInvocation(args[1:], stdout, stderr, options)
	case "apply":
		return prepareApplyInvocation(args[1:], stdout, stderr, options, applyJSONRenderers{
			plan:   clipresent.PrintPlanJSON,
			result: clipresent.PrintApplyResultJSON,
		})
	case "probe":
		if len(args) > 1 && args[1] == "mcp-server" {
			return prepareProbeMCPInvocation(args[2:], stdout, stderr, options)
		}
		return nil
	case "refresh":
		if len(args) > 1 && args[1] == "extension" {
			return prepareRefreshExtensionInvocation(args[2:], stdout, stderr, options)
		}
		return nil
	case "migrate":
		if len(args) > 1 {
			switch args[1] {
			case "state":
				return prepareMigrateStateInvocation(args[2:], stdout, stderr, options)
			case "metadata":
				return prepareMigrateMetadataInvocation(args[2:], stdout, stderr, options)
			}
		}
		return nil
	case "list":
		if len(args) > 1 && isListSubject(args[1]) {
			return prepareListInvocation(args[1], args[2:], stdout, stderr, options)
		}
		return nil
	default:
		return nil
	}
}

func flagBindingDiagnostic(path []string, err error) clipresent.FailureDiagnostic {
	return humanFailureDiagnostic(err).WithGuidance(commandHelpGuidance(path))
}

func commandHelpGuidance(path []string) clipresent.Guidance {
	guidance, _ := clipresent.CommandGuidance(append([]string{"daem", "help"}, path...), "")
	return guidance
}
