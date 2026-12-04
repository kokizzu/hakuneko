#!/bin/sh
set -eu

ROOT=/home/kyz/go/src/hakuneko

printf '%s\n' '--- current local repository ---'
git -C "$ROOT" status --short --branch
printf '%s\n' '--- configured remotes ---'
git -C "$ROOT" remote -v
printf '%s\n' '--- requested fork identity and primary branch ---'
gh repo view kokizzu/Hakuneko --json nameWithOwner,url,defaultBranchRef
