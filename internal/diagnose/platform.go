package diagnose

import (
	"errors"
	"fmt"
	"strings"

	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/platformsupport"
)

// PlatformCheck distinguishes support status from workspace runtime refusal.
func PlatformCheck(assessment platformsupport.PlatformAssessment) findings.Check {
	admission := assessment.TargetAdmission()
	if err := assessment.RequireWorkspaceRuntime(); err != nil {
		check := findings.ErrorCheck("platform", err.Error())
		var runtimeError *platformsupport.UnsupportedRuntimeError
		if errors.As(err, &runtimeError) {
			if _, observed := runtimeError.ObservedVersion(); observed {
				check.NextStep = "upgrade macOS to " + runtimeError.MinimumVersion().String() + " or newer"
			} else {
				check.NextStep = "verify /usr/bin/sw_vers --productVersion, then rerun daem doctor"
			}
			return check
		}
		check.NextStep = "run daem on an admitted platform: " + strings.Join(admittedPlatformNames(), ", ")
		return check
	}

	supported := admission.IsAdmitted()
	supportDetail := "is an admitted product target"
	if !supported {
		supportDetail = "can attempt workspace workflows without official support"
	}

	detail := fmt.Sprintf("%s %s (verification=%s)", admission.Target(), supportDetail, admission.Verification())
	if minimum, required := assessment.RuntimeRequirement(); required {
		observed, _ := assessment.RuntimeObservation().Version()
		detail = fmt.Sprintf(
			"%s %s (runtime=macOS %s; required>=%s; verification=%s)",
			admission.Target(),
			supportDetail,
			observed,
			minimum,
			admission.Verification(),
		)
	}
	if !supported {
		return findings.WarnCheck("platform", detail)
	}
	return findings.OKCheck("platform", detail)
}

func admittedPlatformNames() []string {
	targets := platformsupport.AdmittedTargets()
	names := make([]string, 0, len(targets))
	for _, target := range targets {
		names = append(names, target.String())
	}
	return names
}
