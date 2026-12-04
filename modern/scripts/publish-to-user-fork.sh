#!/bin/sh
set -eu

ROOT=/home/kyz/go/src/hakuneko
REMOTE=fork
REPOSITORY=kokizzu/Hakuneko
BRANCH=master
PLAN_FILE=/tmp/hakuneko-kokizzu-modern-overlay.plan
MANIFEST_FILE=/tmp/hakuneko-kokizzu-modern-overlay.manifest
REMOTE_REF=refs/remotes/fork/master
TAB=$(printf '\t')

fail() {
	printf '%s\n' "$*" >&2
	exit 1
}

verify_target() {
	default_branch=$(gh repo view "$REPOSITORY" --json defaultBranchRef --jq '.defaultBranchRef.name')
	[ "$default_branch" = "$BRANCH" ] || fail "Target primary branch changed to $default_branch; review before publishing."
	remote_url=$(git -C "$ROOT" remote get-url "$REMOTE")
	case "$remote_url" in
		*github.com/kokizzu/hakuneko.git) ;;
		*) fail "Remote $REMOTE no longer points to $REPOSITORY: $remote_url" ;;
	esac
}

refresh_target() {
	git -C "$ROOT" fetch --no-tags "$REMOTE" "+refs/heads/$BRANCH:$REMOTE_REF"
}

plan() {
	verify_target
	[ "$(git -C "$ROOT" branch --show-current)" = master ] || fail 'Refusing to plan from a non-primary local branch.'
	refresh_target
	local_head=$(git -C "$ROOT" rev-parse HEAD)
	fork_head=$(git -C "$ROOT" rev-parse "$REMOTE_REF")
	modern_tree=$(git -C "$ROOT" rev-parse "$local_head:modern")
	workflow_files=$(git -C "$ROOT" ls-tree -r --name-only "$REMOTE_REF" -- .github/workflows)
	if [ -n "$workflow_files" ]; then
		printf '%s\n' 'Workflow files currently present on the fork:' "$workflow_files" >&2
		fail 'Refusing to publish while workflow files remain on the fork.'
	fi
	git -C "$ROOT" ls-tree -r --full-tree "$local_head" -- modern > "$MANIFEST_FILE.tmp"
	[ -s "$MANIFEST_FILE.tmp" ] || fail 'The committed modern/ subtree is empty.'
	printf 'repository=%s\nbranch=%s\nfork_head=%s\nsource_head=%s\nmodern_tree=%s\n' \
		"$REPOSITORY" "$BRANCH" "$fork_head" "$local_head" "$modern_tree" > "$PLAN_FILE.tmp"
	mv "$MANIFEST_FILE.tmp" "$MANIFEST_FILE"
	mv "$PLAN_FILE.tmp" "$PLAN_FILE"
	printf 'Target: %s %s at %s\n' "$REPOSITORY" "$BRANCH" "$fork_head"
	printf 'Source: local %s, modern tree %s\n' "$local_head" "$modern_tree"
	printf '%s\n' 'Overlay selection: committed modern/ files only; no workflow files.'
	git -C "$ROOT" diff --name-status "$REMOTE_REF" "$local_head" -- modern
	printf '%s\n' 'Reviewed plan saved for the apply target.'
}

apply_plan() {
	[ -s "$PLAN_FILE" ] && [ -s "$MANIFEST_FILE" ] || fail 'Run publish-user-fork-plan and review its exact file list first.'
	verify_target
	refresh_target
	plan_repository=
	plan_branch=
	plan_fork_head=
	plan_source_head=
	plan_modern_tree=
	while IFS='=' read -r key value; do
		case "$key" in
			repository) plan_repository=$value ;;
			branch) plan_branch=$value ;;
			fork_head) plan_fork_head=$value ;;
			source_head) plan_source_head=$value ;;
			modern_tree) plan_modern_tree=$value ;;
		esac
	done < "$PLAN_FILE"
	[ "$plan_repository" = "$REPOSITORY" ] || fail 'The reviewed plan targets a different repository.'
	[ "$plan_branch" = "$BRANCH" ] || fail 'The reviewed plan targets a different branch.'
	[ "$(git -C "$ROOT" rev-parse "$REMOTE_REF")" = "$plan_fork_head" ] || fail 'The fork branch changed after the plan; generate and review a fresh plan.'
	[ "$(git -C "$ROOT" rev-parse HEAD)" = "$plan_source_head" ] || fail 'The local source commit changed after the plan; generate and review a fresh plan.'
	[ "$(git -C "$ROOT" rev-parse "$plan_source_head:modern")" = "$plan_modern_tree" ] || fail 'The modern/ tree changed after the plan.'
	[ -z "$(git -C "$ROOT" ls-tree -r --name-only "$REMOTE_REF" -- .github/workflows)" ] || fail 'Workflow files appeared on the fork after the plan.'

	temporary=$(mktemp -d /tmp/hakuneko-kokizzu-publish.XXXXXX)
	trap 'rm -rf "$temporary"' EXIT HUP INT TERM
	index_file="$temporary/index"
	GIT_INDEX_FILE="$index_file" git -C "$ROOT" read-tree "$REMOTE_REF"
	while IFS="$TAB" read -r metadata path; do
		set -- $metadata
		mode=$1
		type=$2
		object=$3
		[ "$type" = blob ] || fail "Plan contains a non-blob entry: $path"
		case "$path" in
			modern/*) ;;
			*) fail "Plan contains a path outside modern/: $path" ;;
		esac
		GIT_INDEX_FILE="$index_file" git -C "$ROOT" update-index --add --cacheinfo "$mode,$object,$path"
	done < "$MANIFEST_FILE"
	tree=$(GIT_INDEX_FILE="$index_file" git -C "$ROOT" write-tree)
	fork_tree=$(git -C "$ROOT" rev-parse "$REMOTE_REF^{tree}")
	[ "$tree" != "$fork_tree" ] || fail 'The planned overlay has no file changes.'
	commit=$(printf '%s\n\n%s\n' 'Add Go and Svelte MPA HakuNeko app' 'Overlay the reviewed modern/ tree on the user fork primary branch.' | git -C "$ROOT" commit-tree "$tree" -p "$plan_fork_head")
	git -C "$ROOT" merge-base --is-ancestor "$plan_fork_head" "$commit" || fail 'The generated commit is not a fast-forward of the user fork.'
	printf 'Pushing commit %s to %s %s\n' "$commit" "$REPOSITORY" "$BRANCH"
	git -C "$ROOT" push "$REMOTE" "$commit:refs/heads/$BRANCH"
	refresh_target
	[ "$(git -C "$ROOT" rev-parse "$REMOTE_REF")" = "$commit" ] || fail 'The remote branch does not point to the published commit after push.'
	[ -z "$(git -C "$ROOT" ls-tree -r --name-only "$REMOTE_REF" -- .github/workflows)" ] || fail 'Workflow files are present after publishing.'
	printf 'Published and verified %s on %s %s.\n' "$commit" "$REPOSITORY" "$BRANCH"
}

case "$1" in
	plan) plan ;;
	apply) apply_plan ;;
	*) fail "Usage: $0 plan|apply" ;;
esac
