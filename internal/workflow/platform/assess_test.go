package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/isty2e/daem/internal/platformsupport"
)

func TestAssessObservesOnlyRuntimesThatRequireVersionEvidence(t *testing.T) {
	version, err := platformsupport.ParseMacOSProductVersion("26.0")
	if err != nil {
		t.Fatal(err)
	}
	observation, err := platformsupport.NewRuntimeObservation(version)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		goos     string
		goarch   string
		observes bool
		allowed  bool
	}{
		{goos: "darwin", goarch: "arm64", observes: true, allowed: true},
		{goos: "darwin", goarch: "amd64", observes: true, allowed: true},
		{goos: "linux", goarch: "amd64", allowed: true},
		{goos: "linux", goarch: "arm64", allowed: true},
		{goos: "windows", goarch: "amd64"},
	} {
		t.Run(test.goos+"/"+test.goarch, func(t *testing.T) {
			calls := 0
			observer := func(context.Context) (platformsupport.RuntimeObservation, error) {
				calls++
				return observation, nil
			}
			assessment, err := Assess(t.Context(), testAdmission(t, test.goos, test.goarch), observer)
			if err != nil {
				t.Fatal(err)
			}
			if calls > 1 || (calls == 1) != test.observes {
				t.Fatalf("observer calls=%d, want observed=%t", calls, test.observes)
			}
			if err := assessment.RequireWorkspaceRuntime(); (err == nil) != test.allowed {
				t.Fatalf("want allowed=%t, err=%v", test.allowed, err)
			}
		})
	}
}

func TestAssessRefusesIntelMacWhenVersionCannotBeObserved(t *testing.T) {
	assessment, err := Assess(t.Context(), testAdmission(t, "darwin", "amd64"), func(context.Context) (platformsupport.RuntimeObservation, error) {
		return platformsupport.NewRuntimeObservationFailure(platformsupport.RuntimeObservationInvalidOutput)
	})
	if err != nil {
		t.Fatal(err)
	}

	var runtimeError *platformsupport.UnsupportedRuntimeError
	err = assessment.RequireWorkspaceRuntime()
	if !errors.As(err, &runtimeError) || runtimeError.ObservationReason() != platformsupport.RuntimeObservationInvalidOutput {
		t.Fatalf("expected refusal with the observed failure reason, got %v", err)
	}
}

func TestAssessPropagatesCancellationWithoutObservation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	_, err := Assess(ctx, testAdmission(t, "darwin", "arm64"), func(context.Context) (platformsupport.RuntimeObservation, error) {
		called = true
		return platformsupport.RuntimeObservation{}, nil
	})
	if !errors.Is(err, context.Canceled) || called {
		t.Fatalf("error=%v called=%t, want canceled without observer", err, called)
	}
}

func TestAssessRequiresContext(t *testing.T) {
	if _, err := Assess(nil, testAdmission(t, "darwin", "arm64"), nil); err == nil {
		t.Fatal("Assess accepted nil context")
	}
}

func testAdmission(t *testing.T, goos string, goarch string) platformsupport.Admission {
	t.Helper()
	admission, err := platformsupport.Lookup(goos, goarch)
	if err != nil {
		t.Fatal(err)
	}
	return admission
}
