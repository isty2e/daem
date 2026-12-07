//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/isty2e/daem/internal/cli"
)

const (
	confirmationPTYHelperMode = "DAEM_CONFIRMATION_PTY_HELPER"
	subprocessTestTimeout     = 30 * time.Second
)

func TestMainConfirmationPTYRejectsRedirectedOrPipedRoles(t *testing.T) {
	tests := []struct {
		name       string
		stdin      io.Reader
		stdoutTTY  bool
		stderrTTY  bool
		diagnostic func(*confirmationPTYProcess) string
	}{
		{
			name:      "stdout redirected",
			stdoutTTY: false,
			stderrTTY: true,
			diagnostic: func(process *confirmationPTYProcess) string {
				return process.terminal.String()
			},
		},
		{
			name:      "stderr redirected",
			stdoutTTY: true,
			stderrTTY: false,
			diagnostic: func(process *confirmationPTYProcess) string {
				return process.stderr.String()
			},
		},
		{
			name:      "stdin piped",
			stdin:     strings.NewReader("yes\n"),
			stdoutTTY: true,
			stderrTTY: true,
			diagnostic: func(process *confirmationPTYProcess) string {
				return process.terminal.String()
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manifestPath := writePTYApplyFixture(t)
			process := startConfirmationPTYProcess(t, manifestPath, test.stdin, test.stdoutTTY, test.stderrTTY)
			if test.stdin != nil {
				// Read the piped-input refusal only after the child has exited.
				select {
				case <-process.exited:
				case <-time.After(subprocessTestTimeout):
					t.Fatal("piped-input helper did not exit")
				}
			}
			if exitCode := process.Wait(t); exitCode != 2 {
				t.Fatalf("exit code = %d, terminal = %q stdout = %q stderr = %q", exitCode, process.terminal.String(), process.stdout.String(), process.stderr.String())
			}
			diagnostic := test.diagnostic(process)
			if !strings.Contains(diagnostic, "non-interactive apply requires --yes") || strings.Contains(diagnostic, "Proceed with apply?") {
				t.Fatalf("diagnostic = %q", diagnostic)
			}
			assertPTYApplyNotMutated(t, manifestPath)
		})
	}
}

func TestMainConfirmationPTYDeclineEOFAcceptance(t *testing.T) {
	tests := []struct {
		name            string
		answer          []byte
		wantExit        int
		appliedResource string
	}{
		{name: "decline", answer: []byte("no\n"), wantExit: 1},
		{name: "eof", answer: []byte{4}, wantExit: 1},
		{name: "affirmative then eof", answer: []byte{'y', 'e', 's', 4}, wantExit: 1},
		{name: "success", answer: []byte("yes\n"), wantExit: 0, appliedResource: "instruction/project"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manifestPath := writePTYApplyFixture(t)
			process := startConfirmationPTYProcess(t, manifestPath, nil, true, true)
			process.WaitForOutput(t, "Proceed with apply? [y/N]:")
			if _, err := process.master.Write(test.answer); err != nil {
				t.Fatalf("write PTY answer: %v", err)
			}
			if exitCode := process.Wait(t); exitCode != test.wantExit {
				t.Fatalf("exit code = %d, want %d; terminal = %q", exitCode, test.wantExit, process.terminal.String())
			}

			terminal := process.terminal.String()
			if test.appliedResource != "" {
				_, results, found := strings.Cut(terminal, "Apply results:")
				if !found || !strings.Contains(results, test.appliedResource) {
					t.Fatalf("terminal = %q, want apply result for %q", terminal, test.appliedResource)
				}
				assertPTYApplyContent(t, manifestPath, "shared instructions\n")
			} else {
				if !strings.Contains(terminal, "apply canceled") {
					t.Fatalf("terminal = %q, want cancellation diagnostic", terminal)
				}
				assertPTYApplyNotMutated(t, manifestPath)
			}
		})
	}
}

func TestMainConfirmationPTYCtrlCInterruptsBlockedRead(t *testing.T) {
	manifestPath := writePTYApplyFixture(t)
	process := startConfirmationPTYProcess(t, manifestPath, nil, true, true)
	process.WaitForOutput(t, "Proceed with apply? [y/N]:")

	if err := process.command.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("send SIGINT: %v", err)
	}
	if exitCode := process.Wait(t); exitCode != 130 {
		t.Fatalf("exit code = %d, want 130; terminal = %q", exitCode, process.terminal.String())
	}
	if !strings.Contains(process.terminal.String(), "apply failed: apply was cancelled before effects") {
		t.Fatalf("terminal = %q, want closed cancellation detail", process.terminal.String())
	}
	assertPTYApplyNotMutated(t, manifestPath)
}

func TestMainConfirmationPTYHangupCancelsWithoutEffects(t *testing.T) {
	manifestPath := writePTYApplyFixture(t)
	process := startConfirmationPTYProcess(t, manifestPath, nil, true, true)
	process.WaitForOutput(t, "Proceed with apply? [y/N]:")
	if err := process.command.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	if exitCode := process.Wait(t); exitCode != 129 {
		t.Fatalf("exit code = %d, want 129", exitCode)
	}
	assertPTYApplyNotMutated(t, manifestPath)
}

func TestMainConfirmationPTYLossCancelsWithoutEffects(t *testing.T) {
	manifestPath := writePTYApplyFixture(t)
	process := startConfirmationPTYProcess(t, manifestPath, nil, true, true)
	process.WaitForOutput(t, "Proceed with apply? [y/N]:")
	if err := process.command.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	if err := process.master.Close(); err != nil {
		t.Fatal(err)
	}
	if exitCode := process.Wait(t); exitCode != 1 && exitCode != 129 {
		t.Fatalf("exit code = %d, want confirmation failure 1 or hangup 129", exitCode)
	}
	assertPTYApplyNotMutated(t, manifestPath)
}

func TestConfirmationPTYHelperProcess(t *testing.T) {
	if os.Getenv(confirmationPTYHelperMode) == "" {
		return
	}
	separator := -1
	for index, argument := range os.Args {
		if argument == "--" {
			separator = index
			break
		}
	}
	if separator < 0 || separator+1 >= len(os.Args) {
		t.Fatal("confirmation PTY helper arguments are missing")
	}
	os.Args = append([]string{"daem"}, os.Args[separator+1:]...)
	main()
}

type confirmationPTYProcess struct {
	command  *exec.Cmd
	master   *os.File
	terminal bytes.Buffer
	stdout   bytes.Buffer
	stderr   bytes.Buffer
	exited   chan struct{}
	waitErr  error
}

func startConfirmationPTYProcess(t *testing.T, manifestPath string, stdin io.Reader, stdoutTTY bool, stderrTTY bool) *confirmationPTYProcess {
	return startConfirmationPTYProcessWithEnv(t, manifestPath, stdin, stdoutTTY, stderrTTY)
}

func startConfirmationPTYProcessWithEnv(
	t *testing.T,
	manifestPath string,
	stdin io.Reader,
	stdoutTTY bool,
	stderrTTY bool,
	extraEnv ...string,
) *confirmationPTYProcess {
	return startConfirmationPTYCommandProcessWithEnv(
		t,
		[]string{"apply", "--manifest", manifestPath},
		stdin,
		stdoutTTY,
		stderrTTY,
		extraEnv...,
	)
}

func startConfirmationPTYCommandProcessWithEnv(
	t *testing.T,
	arguments []string,
	stdin io.Reader,
	stdoutTTY bool,
	stderrTTY bool,
	extraEnv ...string,
) *confirmationPTYProcess {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	commandArguments := append([]string{"-test.run=^TestConfirmationPTYHelperProcess$", "--"}, arguments...)
	command := exec.Command(executable, commandArguments...)
	command.Env = append(os.Environ(), confirmationPTYHelperMode+"=1")
	command.Env = append(command.Env, extraEnv...)

	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	// Darwin can discard queued output when the last slave closes.
	closePTY := func() {
		_ = master.Close()
		_ = terminal.Close()
	}

	process := &confirmationPTYProcess{command: command, master: master, exited: make(chan struct{})}
	if stdin == nil {
		command.Stdin = terminal
		command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	} else {
		command.Stdin = stdin
	}
	command.Stdout, command.Stderr = terminal, terminal
	if !stdoutTTY {
		command.Stdout = &process.stdout
	}
	if !stderrTTY {
		command.Stderr = &process.stderr
	}

	if err := command.Start(); err != nil {
		closePTY()
		t.Fatalf("start PTY helper: %v", err)
	}
	go func() {
		process.waitErr = command.Wait()
		close(process.exited)
	}()
	t.Cleanup(func() {
		_ = command.Process.Kill()
		closePTY()
		<-process.exited
	})
	return process
}

func (process *confirmationPTYProcess) WaitForOutput(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(subprocessTestTimeout)
	for time.Now().Before(deadline) {
		process.drainOutput(t)
		if strings.Contains(process.terminal.String(), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q; terminal = %q", want, process.terminal.String())
}

func (process *confirmationPTYProcess) Wait(t *testing.T) int {
	t.Helper()
	timeout := time.After(subprocessTestTimeout)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()

waiting:
	for {
		select {
		case <-process.exited:
			break waiting
		case <-tick.C:
			process.drainOutput(t)
		case <-timeout:
			t.Fatalf("timed out waiting for PTY helper; terminal = %q", process.terminal.String())
		}
	}
	process.drainOutput(t)

	waitErr := process.waitErr
	if waitErr == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		t.Fatalf("wait PTY helper: %v", waitErr)
	}
	return exitErr.ExitCode()
}

func (process *confirmationPTYProcess) drainOutput(t *testing.T) {
	t.Helper()
	fd := int(process.master.Fd())
	if fd < 0 { // The terminal-loss test closes the master deliberately.
		return
	}
	// Fd may restore blocking mode on pollable files, so set it after Fd.
	if err := syscall.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	var chunk [4096]byte
	for {
		n, err := syscall.Read(fd, chunk[:])
		switch err {
		case syscall.EINTR:
			continue
		case nil:
			if n == 0 {
				return
			}
			process.terminal.Write(chunk[:n])
		case syscall.EAGAIN, syscall.EIO: // No queued bytes, or a hung-up Linux PTY.
			return
		default:
			t.Fatalf("read PTY output: %v", err)
		}
	}
}

func writePTYApplyFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	manifestPath := filepath.Join(root, "daem.toml")
	if err := os.MkdirAll(filepath.Join(root, "instructions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "instructions", "AGENTS.md"), []byte("shared instructions\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := `version = 1
targets = ["codex"]

[instructions.project]
source = "instructions/AGENTS.md"
targets = ["codex"]
`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	lockPTYManifest(t, manifestPath)
	return manifestPath
}

func lockPTYManifest(t *testing.T, manifestPath string) {
	t.Helper()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if exitCode := cli.RunWithOptions(
		[]string{"lock", "--manifest", manifestPath},
		cli.RunOptions{Stdout: &stdout, Stderr: &stderr},
	); exitCode != 0 {
		t.Fatalf("lock exit code = %d stdout = %q stderr = %q", exitCode, stdout.String(), stderr.String())
	}
}

func assertPTYApplyNotMutated(t *testing.T, manifestPath string) {
	t.Helper()
	root := filepath.Dir(manifestPath)
	for _, path := range []string{filepath.Join(root, "AGENTS.md"), filepath.Join(root, ".daem")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("path %q exists or stat failed unexpectedly: %v", path, err)
		}
	}
}

func assertPTYApplyContent(t *testing.T, manifestPath string, want string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(filepath.Dir(manifestPath), "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != want {
		t.Fatalf("applied content = %q, want %q", content, want)
	}
}
