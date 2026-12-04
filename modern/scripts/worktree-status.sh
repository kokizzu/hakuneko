#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."
printf '%s\n' '--- branch and worktree ---'
git status --short --branch
printf '%s\n' '--- unstaged summary ---'
git diff --stat
printf '%s\n' '--- staged summary ---'
git diff --cached --stat
printf '%s\n' '--- scanner regression and command targets ---'
git diff -- domain/scanner_test.go make/check.mk
printf '%s\n' '--- staged diff ---'
git diff --cached
