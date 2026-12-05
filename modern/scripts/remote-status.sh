#!/usr/bin/env sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

printf '%s\n' '--- current branch ---'
git status --short --branch --untracked-files=all
printf '%s\n' '--- remotes and advertised default branches ---'
for remote in $(git remote); do
	url=$(git remote get-url "$remote")
	default_ref=$(git ls-remote --symref "$remote" HEAD | awk '$1 == "ref:" { print $2; exit }')
	printf '%s\t%s\t%s\n' "$remote" "$url" "${default_ref:-unknown}"
done
printf '\n--- verified fork sync plan ---\n'
node "$(dirname "$0")/release-sync-plan.mjs"
