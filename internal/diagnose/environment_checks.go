package diagnose

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	physicalhostpath "github.com/isty2e/daem/internal/assurance/observe/hostpath"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/effect/physicalwork"
	"github.com/isty2e/daem/internal/findings"
	"github.com/isty2e/daem/internal/output"
	daempaths "github.com/isty2e/daem/internal/paths"
	"github.com/isty2e/daem/internal/subprocess"
	targetpkg "github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

type hostObservationMode uint8

const (
	hostObservationFull hostObservationMode = iota
	hostObservationIndependent
)

func EnvironmentChecks(
	ctx context.Context,
	paths daempaths.Paths,
	projectPlacementAllowed bool,
	selection targetselection.Selection,
	resourceKinds map[entity.Kind]struct{},
	includePassivePluginDiagnostics bool,
) []findings.Check {
	return environmentChecks(
		ctx,
		paths,
		projectPlacementAllowed,
		selection,
		resourceKinds,
		includePassivePluginDiagnostics,
		hostObservationFull,
	)
}

// IndependentEnvironmentChecks reports in-memory capability and host-config
// grammar. Git execution, cache/symlink readiness, and descriptor-relative
// plugin observation are named unsupported instead of being probed.
func IndependentEnvironmentChecks(
	ctx context.Context,
	paths daempaths.Paths,
	projectPlacementAllowed bool,
	selection targetselection.Selection,
	resourceKinds map[entity.Kind]struct{},
	includePassivePluginDiagnostics bool,
) []findings.Check {
	return environmentChecks(
		ctx,
		paths,
		projectPlacementAllowed,
		selection,
		resourceKinds,
		includePassivePluginDiagnostics,
		hostObservationIndependent,
	)
}

func environmentChecks(
	ctx context.Context,
	paths daempaths.Paths,
	projectPlacementAllowed bool,
	selection targetselection.Selection,
	resourceKinds map[entity.Kind]struct{},
	includePassivePluginDiagnostics bool,
	observation hostObservationMode,
) []findings.Check {
	if ctx == nil {
		ctx = context.Background()
	}
	checks := make([]findings.Check, 0, 8)
	if observation == hostObservationIndependent {
		checks = append(
			checks,
			unsupportedCheck("git", "git version and object-format observation cannot be honored on this platform"),
			unsupportedCheck("cache", "cache-directory readiness cannot be honored on this platform"),
			unsupportedCheck("symlink", "symlink-placement probing cannot be honored on this platform"),
		)
	} else {
		checks = append(checks, gitCheck(ctx), cacheCheck(paths.CacheDir), symlinkCheck())
	}
	for _, storage := range []struct{ name, path string }{
		{"workspace_storage", paths.ManifestRoot},
		{"state_storage", paths.StateDir},
		{"data_storage", paths.DataDir},
	} {
		if storage.path == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return checks
		}
		if observation == hostObservationIndependent {
			checks = append(checks, unsupportedCheck(storage.name, "storage readiness cannot be honored on this platform"))
		} else {
			checks = append(checks, directoryCheck(storage.name, storage.path))
		}
	}
	if err := ctx.Err(); err != nil {
		return checks
	}

	homeDirectory, err := paths.UserHomeDir()
	if err != nil {
		checks = append(checks, errorCheck("home", fmt.Sprintf("resolve user home directory: %v", err)))
		return checks
	}

	var codexConfig string
	for _, target := range selection.Targets() {
		if err := ctx.Err(); err != nil {
			return checks
		}
		spec := targetSpecFor(homeDirectory, target)
		if target == targetpkg.TargetCodex && (resourceKindSelected(resourceKinds, entity.KindHook) || includePassivePluginDiagnostics) {
			destination, _ := output.NewDestination(output.RootCodexHome, "config.toml")
			path, resolveErr := physicalhostpath.NewResolver(paths).Resolve(destination, physicalwork.NewPathBudget())
			if resolveErr != nil {
				checks = append(checks, warnCheck("target=codex config_file", fmt.Sprintf("selected Codex home unavailable: %v", resolveErr)))
				spec = doctorTargetSpec{}
			} else {
				codexConfig = path
				spec.ConfigRoot, spec.ConfigFiles[0].Path = filepath.Dir(path), path
			}
		}
		if observation == hostObservationIndependent {
			checks = append(checks, independentTargetChecks(ctx, paths.ManifestRoot, projectPlacementAllowed, target, resourceKinds, spec)...)
			continue
		}
		checks = append(checks, targetChecks(ctx, homeDirectory, paths.ManifestRoot, projectPlacementAllowed, target, resourceKinds, spec)...)
	}
	if includePassivePluginDiagnostics && selection.Includes(targetpkg.TargetCodex) {
		if observation == hostObservationIndependent {
			checks = append(checks, unsupportedCheck(
				"codex_plugin",
				"descriptor-relative Codex plugin observation cannot be honored on this platform",
			))
		} else if codexConfig != "" {
			checks = append(checks, CodexPluginChecks(ctx, codexConfig, selection)...)
		}
	}
	return checks
}

func gitCheck(ctx context.Context) findings.Check {
	return gitEnvironmentCheck(ctx, 5*time.Second, nil)
}

func gitEnvironmentCheck(ctx context.Context, timeout time.Duration, runner subprocess.CommandRunner) findings.Check {
	if ctx == nil {
		ctx = context.Background()
	}
	checkContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	executor := subprocess.NewCommandExecutor(subprocess.CommandOptions{
		Timeout:     timeout,
		OutputLimit: subprocess.DefaultCommandOutputLimit,
		Runner:      runner,
	})

	version := executor.Execute(checkContext, subprocess.CommandAttemptRequest{
		Command: "git",
		Args:    []string{"--version"},
	})
	check := classifyGitVersionAttempt(ctx, checkContext, timeout, version)
	if check.Status != findings.CheckOK {
		return check
	}

	help := executor.Execute(checkContext, subprocess.CommandAttemptRequest{
		Command: "git",
		Args:    []string{"init", "-h"},
	})
	switch {
	case help.TimedOut(), errors.Is(checkContext.Err(), context.DeadlineExceeded) && help.Failed():
		return errorCheck("git", fmt.Sprintf("git check timed out after %s", timeout))
	case help.Canceled() && ctx.Err() != nil:
		return errorCheck("git", fmt.Sprintf("git check stopped by caller context: %v", ctx.Err()))
	}
	if !gitInitHelpAdmitted(help) {
		detail := strings.TrimSpace(help.ErrorDetail())
		if detail == "" {
			detail = "git init -h failed"
		}
		return errorCheck("git", fmt.Sprintf("git init -h failed: %s", detail))
	}
	output := strings.TrimSpace(strings.TrimSpace(help.Stdout()) + "\n" + strings.TrimSpace(help.Stderr()))
	if output == "" {
		return errorCheck("git", gitInitHelpEmptyOutputDetail(help))
	}
	truncated := help.StdoutTruncated() || help.StderrTruncated()
	check.Detail = check.Detail + "; " + gitObjectFormatCapabilityLabel(output, truncated)
	return check
}

const gitHelpUsageExitCode = 129

func gitInitHelpAdmitted(result subprocess.CommandAttemptResult) bool {
	if result.Succeeded() {
		return true
	}
	exitCode, ok := result.ExitCode()
	return ok && exitCode == gitHelpUsageExitCode
}

func gitInitHelpEmptyOutputDetail(result subprocess.CommandAttemptResult) string {
	description := "git init -h returned empty output"
	if result.StdoutTruncated() || result.StderrTruncated() {
		description = "git init -h output capture was truncated or incomplete"
	}
	exitCode := "unknown"
	if code, ok := result.ExitCode(); ok {
		exitCode = fmt.Sprint(code)
	}

	return fmt.Sprintf(
		"%s (exit_code=%s, reason=%q, stdout_truncated=%t, stderr_truncated=%t, error_detail=%q)",
		description, exitCode, result.Reason(), result.StdoutTruncated(), result.StderrTruncated(), result.ErrorDetail(),
	)
}

func classifyGitVersionAttempt(
	caller context.Context,
	checkContext context.Context,
	timeout time.Duration,
	result subprocess.CommandAttemptResult,
) findings.Check {
	switch {
	case result.Canceled() && caller.Err() != nil:
		return errorCheck("git", fmt.Sprintf("git check stopped by caller context: %v", caller.Err()))
	case result.TimedOut(), errors.Is(checkContext.Err(), context.DeadlineExceeded) && result.Failed():
		return errorCheck("git", fmt.Sprintf("git check timed out after %s", timeout))
	case result.Reason() == subprocess.CommandReasonMissingRunner:
		return errorCheck("git", "git executable was not found in PATH")
	case result.Failed():
		detail := strings.TrimSpace(result.ErrorDetail())
		if detail == "" {
			detail = "command failed"
		}
		return errorCheck("git", fmt.Sprintf("git --version failed: %s", detail))
	}

	value := strings.TrimSpace(result.Stdout())
	if value == "" {
		return errorCheck("git", "git --version returned empty output")
	}
	return okCheck("git", value)
}

func gitObjectFormatCapabilityLabel(help string, truncated bool) string {
	if strings.Contains(help, "--object-format") {
		return "object-format sha1,sha256"
	}
	if truncated {
		return "object-format unknown (help output truncated or incomplete)"
	}
	return "object-format sha1"
}

func cacheCheck(cachePath string) findings.Check {
	return directoryCheck("cache", cachePath)
}

func symlinkCheck() findings.Check {
	tempDirectory, err := os.MkdirTemp("", "daem-doctor-symlink-*")
	if err != nil {
		return warnCheck("symlink", fmt.Sprintf("create temporary probe directory: %v", err))
	}
	defer os.RemoveAll(tempDirectory)

	targetPath := filepath.Join(tempDirectory, "target")
	if err := os.WriteFile(targetPath, []byte("doctor\n"), 0o600); err != nil {
		return warnCheck("symlink", fmt.Sprintf("write temporary probe target: %v", err))
	}

	linkPath := filepath.Join(tempDirectory, "link")
	if err := os.Symlink(targetPath, linkPath); err != nil {
		return warnCheck("symlink", fmt.Sprintf("symlink placement unavailable: %v", err))
	}

	return okCheck("symlink", "symlink placement is available")
}
