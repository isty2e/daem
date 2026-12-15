package lock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/isty2e/daem/internal/desired/agentconfig"
	"github.com/isty2e/daem/internal/desired/entity"
	"github.com/isty2e/daem/internal/encoding/configdocument"
	"github.com/isty2e/daem/internal/output"
	lockmodel "github.com/isty2e/daem/internal/realization/lock"
	lockbuild "github.com/isty2e/daem/internal/realization/lock/build"
	"github.com/isty2e/daem/internal/supply/artifact"
	"github.com/isty2e/daem/internal/supply/artifact/access"
	"github.com/isty2e/daem/internal/supply/source"
	"github.com/isty2e/daem/internal/supply/source/acquisition"
	sourceresolution "github.com/isty2e/daem/internal/supply/source/resolution"
	"github.com/isty2e/daem/internal/supply/source/sourcetest"
	"github.com/isty2e/daem/internal/target"
	targetselection "github.com/isty2e/daem/internal/target/selection"
)

type settingObject struct {
	path    string
	version artifact.ResolvedRef
}

func (object settingObject) Resolve(ctx context.Context, spec source.Source, _ acquisition.OperationOptions) (acquisition.Resolution, error) {
	view, err := access.OpenView(object.path)
	if err != nil {
		return acquisition.Resolution{}, err
	}
	hash, err := view.Hash(ctx)
	if err != nil {
		return acquisition.Resolution{}, err
	}
	id, err := source.SourceIDFor(spec)
	if err != nil {
		return acquisition.Resolution{}, err
	}
	identity, err := artifact.NewExactIdentity(id, object.version, view.Kind(), hash)
	if err != nil {
		return acquisition.Resolution{}, err
	}
	return acquisition.NewResolution(spec, identity, view)
}

func (object settingObject) ResolveBatch(ctx context.Context, requests []acquisition.Request, _ acquisition.BatchOptions) ([]acquisition.Result, error) {
	var results []acquisition.Result
	for _, request := range requests {
		resolved, err := object.Resolve(ctx, request.Source(), acquisition.OperationOptions{})
		if err != nil {
			return nil, err
		}
		result, err := acquisition.NewResolutionResult(request, resolved)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, nil
}

func settingS3Config(t *testing.T) agentconfig.Config {
	t.Helper()
	resource, err := agentconfig.New(agentconfig.Spec{
		Name: "settings", Target: target.TargetCodex, Scope: target.ScopeProject, Path: "custom.json", Ownership: agentconfig.OwnershipKeys, Syntax: agentconfig.SyntaxJSON,
		Source: sourcetest.S3(t, "s3://bucket/settings.json", "", "", source.S3ObjectFormatFile),
	})
	if err != nil {
		t.Fatal(err)
	}
	return resource
}

func TestNativeKeyEpochRemovalDemand(t *testing.T) {
	resource := settingS3Config(t)
	env := nativeObservationEnvironment(t, []agentconfig.Config{resource}, nil)
	selection := testSelection(t, "codex")
	scope := SourceScope{}.ForReconciliation(nil)
	key, err := output.NewKeyPath("ui", "model")
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []artifact.ResolvedRef{"", "null", "v1"} {
		t.Run("version="+string(version), func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()
			writeTestFile(t, root, "object", "{}")
			object := settingObject{filepath.Join(root, "object"), version}
			locked, err := lockbuild.BuildNativeDocumentsWithOptions(ctx, env, object, lockbuild.Options{}, nativeKeyObservationLimits())
			if err != nil {
				t.Fatal(err)
			}
			recorder := newReadPathCountingResolver(object)
			epoch, err := ResolveSelectedSourceEpoch(ctx, recorder, env, locked, selection, nativeKeyObservationLimits(), scope)
			if err != nil {
				t.Fatal(err)
			}
			if observed, err := epoch.NativeSource(ctx, resource); err != nil || len(observed.Projections()) != 0 || recorder.requestCount != 0 {
				t.Fatalf("empty set: reads=%d err=%v", recorder.requestCount, err)
			}

			writeTestFile(t, root, "object", `{"ui":1}`)
			members, err := epoch.ObserveKeyMembership(ctx, []entity.ID{resource.ID()})
			if err != nil {
				t.Fatal(err)
			}
			err = members[resource.ID()].CheckAbsence(key)
			if version == "v1" {
				if err != nil || recorder.requestCount != 0 {
					t.Fatalf("immutable lock: reads=%d err=%v", recorder.requestCount, err)
				}
			} else if !errors.Is(err, ErrNativeSourceStale) || recorder.requestCount != 1 {
				t.Fatalf("working object: reads=%d err=%v", recorder.requestCount, err)
			}
		})
	}
}

func TestNativeKeyEpochLegacySet(t *testing.T) {
	fixture := newNativeKeyObservationFixture(t, `{"model":1}`)
	section, err := lockmodel.NewLockedSection(fixture.locked.Locked.Subjects(), nil)
	if err != nil {
		t.Fatal(err)
	}
	legacy := lockmodel.File{Version: lockmodel.LegacyVersion, Locked: section}
	writeTestFile(t, fixture.root, "source.json", `{"model":1,"extra":2}`)
	epoch, err := ResolveSelectedSourceEpoch(t.Context(), sourceresolution.NewObservationBatch(fixture.paths, nil), fixture.environment, legacy, fixture.selection, nativeKeyObservationLimits(), SourceScope{}.ForReconciliation(nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := epoch.NativeSource(t.Context(), fixture.resource); !errors.Is(err, ErrNativeSourceStale) {
		t.Fatalf("legacy evidence cannot qualify independent additions: %v", err)
	}
}

func TestNativeKeyEpochSelectedS3Value(t *testing.T) {
	ctx := t.Context()
	resource := settingS3Config(t)
	env := nativeObservationEnvironment(t, []agentconfig.Config{resource}, nil)
	for _, version := range []artifact.ResolvedRef{"", "null", "v1"} {
		t.Run("version="+string(version), func(t *testing.T) {
			root := t.TempDir()
			writeTestFile(t, root, "object", `{"model":1}`)
			object := settingObject{filepath.Join(root, "object"), version}
			locked, err := lockbuild.BuildNativeDocumentsWithOptions(ctx, env, object, lockbuild.Options{}, nativeKeyObservationLimits())
			if err != nil {
				t.Fatal(err)
			}
			var scope SourceScope
			for _, contract := range locked.Locked.Subjects() {
				if _, realized := contract.Realization(); realized {
					scope, err = OnlyKeySource(contract.SubjectID())
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			writeTestFile(t, root, "object", `{ "other": true, "model": 1 }`)
			epoch, err := ResolveSelectedSourceEpoch(ctx, object, env, locked, testSelection(t, "codex"), nativeKeyObservationLimits(), scope)
			if err != nil {
				t.Fatal(err)
			}
			observed, err := epoch.NativeSource(ctx, resource)
			if version == "v1" {
				if !errors.Is(err, ErrNativeSourceStale) {
					t.Fatalf("changed immutable object: %v", err)
				}
			} else if err != nil || len(observed.Projections()) != 1 {
				t.Fatalf("independent addition changed selected working key: %v", err)
			}
			all, err := epoch.Observations(ctx)
			if err != nil || len(all.ExactSupplies()) != 1 || !all.ExactSupplies()[0].Stale() {
				t.Fatalf("key evidence qualified the entire object: %v", err)
			}
		})
	}
}

func TestNativeKeyEpochObservesEmptyAndNonemptySources(t *testing.T) {
	for _, payload := range []string{`{}`, `{"a":1,"b":{"":true}}`} {
		fixture := newNativeKeyObservationFixture(t, payload)
		check := func(wantStale bool) {
			t.Helper()
			epoch, err := ResolveNativeDocumentSourceEpoch(t.Context(), fixture.paths, fixture.environment, fixture.locked, fixture.selection, nativeKeyObservationLimits())
			if err != nil {
				t.Fatal(err)
			}
			bundle, err := epoch.Observations(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			values := bundle.ExactSupplies()
			resource, _ := fixture.locked.Locked.ExactSupplySubject(fixture.resource.ID())
			if len(values) != 1 || values[0].Subject() != resource.SubjectID() || values[0].Stale() != wantStale {
				t.Fatal("key source, including zero projected keys, was silently skipped or misclassified")
			}
			if _, err := epoch.FileResolution(fixture.resource.ID()); err != nil {
				t.Fatal("key source lost its retained exact view", err)
			}
		}
		check(false)
		// A changed source is stale before refinement, even if its new bytes
		// would not be valid input to a successful lock build.
		if err := os.WriteFile(filepath.Join(fixture.root, "source.json"), []byte("[not current locked source"), 0o600); err != nil {
			t.Fatal(err)
		}
		check(true)
		if _, err := ResolveSourceEpoch(t.Context(), fixture.paths, fixture.environment, fixture.locked, fixture.selection); err == nil {
			t.Fatal("ordinary ingress admitted native keys")
		}
	}
}

func TestNativeKeyEpochRejectsIncompleteOrAlteredProjectionMeaning(t *testing.T) {
	fixture := newNativeKeyObservationFixture(t, `{"a":1,"b":2}`)
	resource, _ := fixture.locked.Locked.ExactSupplySubject(fixture.resource.ID())
	for _, test := range []struct {
		name, payload string
		drop          int
	}{
		{name: "missing all", drop: 2},
		{name: "missing one", drop: 1},
		{name: "changed value", payload: `{"a":99,"b":2}`},
		{name: "extra key", payload: `{"a":1,"b":2,"c":3}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			from := fixture
			if test.payload != "" {
				from = newNativeKeyObservationFixture(t, test.payload)
			}
			subjects := []lockmodel.LockedSubjectContract{resource}
			for _, contract := range from.locked.Locked.Subjects() {
				if _, realized := contract.Realization(); realized {
					if test.drop > 0 {
						test.drop--
						continue
					}
					subjects = append(subjects, contract)
				}
			}
			section, err := lockmodel.NewLockedSection(subjects, nil)
			if err != nil {
				t.Fatal("fixture must pass static correlation so the source check is exercised", err)
			}
			tampered, err := lockmodel.NewDiscoveryFile(section, nil, fixture.environment.Unmanaged())
			if err != nil {
				t.Fatal(err)
			}
			epoch, err := ResolveNativeDocumentSourceEpoch(t.Context(), fixture.paths, fixture.environment, tampered, fixture.selection, nativeKeyObservationLimits())
			if err != nil {
				t.Fatal(err)
			}
			bundle, err := epoch.Observations(t.Context())
			if err != nil || len(bundle.ExactSupplies()) != 1 || !bundle.ExactSupplies()[0].Stale() {
				t.Fatal("unchanged exact source incorrectly proved altered/missing desired projections fresh", err)
			}
		})
	}
}

func TestNativeKeyEpochRetainedViewFailureReturnsNoUsableBundle(t *testing.T) {
	fixture := newNativeKeyObservationFixture(t, `{"a":1}`)
	epoch, err := ResolveNativeDocumentSourceEpoch(t.Context(), fixture.paths, fixture.environment, fixture.locked, fixture.selection, nativeKeyObservationLimits())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.root, "source.json"), []byte(`{"a":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle, err := epoch.Observations(t.Context())
	if err == nil || len(bundle.ExactSupplies()) != 0 {
		t.Fatal("retained-view mismatch became fresh or a partial observation", err)
	}
}

func TestNativeKeyEpochLimitAndCancellationDiscardEarlierSourceFacts(t *testing.T) {
	root := t.TempDir()
	paths := resolveTestPaths(t, filepath.Join(root, "daem.toml"))
	var configs []agentconfig.Config
	for _, input := range []struct{ name, payload string }{{"a-empty", `{}`}, {"z-large", `{"long":"not admitted by the later observation limit"}`}} {
		writeTestFile(t, root, input.name, input.payload)
		spec, err := source.NewLocalSource(filepath.Join(root, input.name), source.LocalSourceModeVendor)
		if err != nil {
			t.Fatal(err)
		}
		config, err := agentconfig.New(agentconfig.Spec{Name: input.name, Source: spec, Target: target.TargetPi, Scope: target.ScopeProject, Path: input.name + ".json", Ownership: agentconfig.OwnershipKeys, Syntax: agentconfig.SyntaxJSON})
		if err != nil {
			t.Fatal(err)
		}
		configs = append(configs, config)
	}
	environment := nativeObservationEnvironment(t, configs, nil)
	resolver, err := sourceresolution.NewResolver(paths)
	if err != nil {
		t.Fatal(err)
	}
	file, err := lockbuild.BuildNativeDocumentsWithOptions(t.Context(), environment, resolver, lockbuild.Options{}, nativeKeyObservationLimits())
	if err != nil {
		t.Fatal(err)
	}
	selection, err := targetselection.ForAvailableTargets(target.SupportedTargets(), []string{"pi"})
	if err != nil {
		t.Fatal(err)
	}
	epoch, err := ResolveNativeDocumentSourceEpoch(t.Context(), paths, environment, file, selection, configdocument.Limits{MaximumBytes: 10, MaximumDepth: 64})
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := epoch.Observations(t.Context())
	if !errors.Is(err, configdocument.ErrLimitExceeded) || len(bundle.ExactSupplies()) != 0 {
		t.Fatal("later source-limit refusal retained an earlier empty-source observation", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	bundle, err = epoch.Observations(ctx)
	if !errors.Is(err, context.Canceled) || len(bundle.ExactSupplies()) != 0 {
		t.Fatal("canceled native-key observation exposed source facts", err)
	}
}

func nativeKeyObservationLimits() configdocument.Limits {
	return configdocument.Limits{MaximumBytes: 1 << 20, MaximumDepth: 64}
}

func newNativeKeyObservationFixture(t *testing.T, payload string) nativeObservationFixture {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, root, "source.json", payload)
	paths := resolveTestPaths(t, filepath.Join(root, "daem.toml"))
	spec, err := source.NewLocalSource(filepath.Join(root, "source.json"), source.LocalSourceModeVendor)
	if err != nil {
		t.Fatal(err)
	}
	resource, err := agentconfig.New(agentconfig.Spec{Name: "native", Source: spec, Target: target.TargetPi, Scope: target.ScopeProject, Path: "custom.json", Ownership: agentconfig.OwnershipKeys, Syntax: agentconfig.SyntaxJSON})
	if err != nil {
		t.Fatal(err)
	}
	environment := nativeObservationEnvironment(t, []agentconfig.Config{resource}, nil)
	resolver, err := sourceresolution.NewResolver(paths)
	if err != nil {
		t.Fatal(err)
	}
	file, err := lockbuild.BuildNativeDocumentsWithOptions(t.Context(), environment, resolver, lockbuild.Options{}, nativeKeyObservationLimits())
	if err != nil {
		t.Fatal(err)
	}
	selection, err := targetselection.ForAvailableTargets(target.SupportedTargets(), []string{"pi"})
	if err != nil {
		t.Fatal(err)
	}
	return nativeObservationFixture{root, paths, resource, environment, file, selection}
}
