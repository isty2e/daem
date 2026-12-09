package cli_test

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/isty2e/daem/test/testkit"
)

func TestApplyQuotedSiblingDoesNotBlockReplacingInstalledHookAsset(t *testing.T) {
	root, manifest, installed := installSharedGuard(t)
	const siblingContents = "#!/bin/sh\n: manual copy\n"
	sibling := filepath.Join(filepath.Dir(installed), "asset backup")
	testkit.WriteFile(t, filepath.Dir(sibling), filepath.Base(sibling), siblingContents)
	codexOnly := strings.Replace(hookAssetManifest("{hook_file:guard} --check"),
		"targets = [\"codex\", \"claude-code\"]\ntimeout = 5", "targets = [\"codex\"]\ntimeout = 5", 1)
	claude := "\n[[hook]]\nname = 'manual-copy'\nevent = 'Stop'\ncommand = " +
		strconv.Quote("sh -c 'cat \"$1\"' -- '"+sibling+"'") + "\ntargets = ['claude-code']\n"
	testkit.WriteFile(t, root, "daem.toml", codexOnly+claude)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	runHookAssetCLI(t, []string{"apply", "--yes", "--manifest", manifest}, 0)

	claudePath := filepath.Join(root, ".claude", "settings.json")
	claudeBefore := string(testkit.ReadFile(t, claudePath))
	if !strings.Contains(claudeBefore, "'"+sibling+"'") {
		t.Fatal("Claude's installed command did not switch to the quoted sibling")
	}
	const replacement = "#!/bin/sh\n: next version\n"
	testkit.WriteFile(t, root, "hooks/guard.sh", replacement)
	runHookAssetCLI(t, []string{"lock", "--manifest", manifest}, 0)
	runHookAssetCLI(t, []string{"apply", "--target", "codex", "--yes", "--manifest", manifest}, 0)

	testkit.AssertPathMissing(t, installed)
	replacementPath := hookAssetDestination(root, "guard", hookAssetHash(replacement, true))
	testkit.AssertFileContent(t, replacementPath, replacement)
	codexPath := filepath.Join(root, ".codex", "hooks.json")
	if !strings.Contains(string(testkit.ReadFile(t, codexPath)), replacementPath) {
		t.Fatal("Codex did not switch to the replacement file")
	}
	testkit.AssertFileContent(t, claudePath, claudeBefore)
	testkit.AssertFileContent(t, sibling, siblingContents)
}
