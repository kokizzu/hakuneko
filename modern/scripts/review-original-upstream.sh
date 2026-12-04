#!/bin/sh
set -eu

ROOT=/home/kyz/go/src/hakuneko
ORIGINAL=manga-download/hakuneko
FORK=kokizzu/Hakuneko
ORIGINAL_BRANCH=$(gh repo view "$ORIGINAL" --json defaultBranchRef --jq '.defaultBranchRef.name')
FORK_BRANCH=$(gh repo view "$FORK" --json defaultBranchRef --jq '.defaultBranchRef.name')
ORIGINAL_REF="origin/$ORIGINAL_BRANCH"
FORK_REF="fork/$FORK_BRANCH"

printf 'Original: %s (%s)\n' "$ORIGINAL" "$ORIGINAL_BRANCH"
printf 'Fork: %s (%s)\n' "$FORK" "$FORK_BRANCH"
printf 'Local branch: '
git -C "$ROOT" branch --show-current
printf 'Origin remote: '
git -C "$ROOT" remote get-url origin
printf 'Fork remote: '
git -C "$ROOT" remote get-url fork

git -C "$ROOT" fetch --no-tags origin "+refs/heads/$ORIGINAL_BRANCH:refs/remotes/origin/$ORIGINAL_BRANCH"
git -C "$ROOT" fetch --no-tags fork "+refs/heads/$FORK_BRANCH:refs/remotes/fork/$FORK_BRANCH"

printf '%s\n' '--- GitHub compare: original primary against the user fork ---'
if ! gh api "repos/$ORIGINAL/compare/$ORIGINAL_BRANCH...kokizzu:$FORK_BRANCH" --jq '{status, ahead_by, behind_by, files: [.files[]?.filename]}'; then
	printf '%s\n' 'GitHub compare did not return a comparison; continuing with fetched branch trees.'
fi
printf '%s\n' '--- local reachable-commit counts: original...fork ---'
git -C "$ROOT" rev-list --left-right --count "$ORIGINAL_REF...$FORK_REF"
printf '%s\n' '--- local branch relative to the user fork ---'
git -C "$ROOT" rev-list --left-right --count "$FORK_REF...HEAD"
git -C "$ROOT" diff --name-status "$FORK_REF" HEAD
printf '%s\n' '--- local commit difference: original commits absent from the fork ---'
git -C "$ROOT" log --oneline --no-merges --max-count=100 "$FORK_REF..$ORIGINAL_REF"
printf '%s\n' '--- local tree difference between the fork and original primary branches ---'
git -C "$ROOT" diff --name-status "$FORK_REF" "$ORIGINAL_REF"
printf '%s\n' '--- shared deploy script change from fork to original ---'
git -C "$ROOT" diff --no-ext-diff --unified=5 "$FORK_REF" "$ORIGINAL_REF" -- deploy-web.js
printf '%s\n' '--- workflow files on the fork primary branch ---'
git -C "$ROOT" ls-tree -r --name-only "$FORK_REF" -- .github/workflows
printf '%s\n' '--- workflow files on the original primary branch ---'
git -C "$ROOT" ls-tree -r --name-only "$ORIGINAL_REF" -- .github/workflows
