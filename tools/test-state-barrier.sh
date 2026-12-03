#!/usr/bin/env bash

set -euo pipefail

repository_root=$(git rev-parse --show-toplevel)
cd "${repository_root}"

usage() {
	cat >&2 <<'EOF'
usage: tools/test-state-barrier.sh [--race]
EOF
}

race=0
case ${1:-} in
"")
	;;
--race)
	race=1
	;;
*)
	usage
	exit 2
	;;
esac
if (($# > 1)); then
	usage
	exit 2
fi

export GOENV=off
unset GOFLAGS
export GOWORK=off

arguments=(-mod=readonly -count=1)
if ((race)); then
	tools/test-race-proof.sh
	export GORACE=atexit_sleep_ms=0
	arguments+=(-race)
fi

if [[ $(go env GOOS) == windows ]]; then
	go test "${arguments[@]}" \
		-run '^(TestFirstIncarnationFaultMatrix|TestEnsureStateDirForEffectFaultMatrix|TestAbandonedResidueFenceSurvivesRetryThenClears)$' \
		./internal/recoverygate
	exec go test "${arguments[@]}" \
		-run '^TestClassifyAdmittedStatesAndCleanupAuthority$' \
		./internal/effect/journal/retirement
fi
packages=$(tools/test.sh packages state-barrier)
if [[ -z ${packages} ]]; then
	echo "State Barrier lane has no test packages" >&2
	exit 1
fi
# Package import paths cannot contain whitespace.
# shellcheck disable=SC2086
exec tools/test-go.sh "${arguments[@]}" ${packages}
