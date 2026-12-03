#!/usr/bin/env bash

set -euo pipefail

# Success is permission to skip Go checks, not the default.
[[ $# == 2 ]] || exit 1
base=$(git rev-parse --verify HEAD^1) || exit 1
head=$(git rev-parse --verify HEAD^2) || exit 1
[[ $base == "$1" && $head == "$2" ]] || exit 1
if git rev-parse --quiet --verify HEAD^3 >/dev/null; then
	exit 1
fi

# Read the whole diff, including both paths of a rename. Only regular,
# non-executable document blobs qualify; examples and installer inputs do not.
documents='^(README\.md|CONTRIBUTING\.md|docs/[^/]+\.md|openspec/README\.md|openspec/specs/[^/]+/spec\.md|architecture/(README\.md|(domain/)?[^/]+\.c4))$'
git diff --no-ext-diff --no-renames --raw -z "$1" HEAD -- | (
	seen=false
	while IFS= read -r -d '' entry; do
		IFS= read -r -d '' filename || exit 1
		read -r previous_mode current_mode _previous _current change <<< "${entry#:}"
		case "$previous_mode:$current_mode:$change" in
		000000:100644:A | 100644:100644:M | 100644:000000:D) ;;
		*) exit 1 ;;
		esac
		[[ $filename != docs/install.md && $filename =~ $documents ]] || exit 1
		seen=true
	done
	"$seen"
)
