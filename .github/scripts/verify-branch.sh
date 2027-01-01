#!/usr/bin/env bash
# Copyright Mondoo, Inc. 2024, 2027
# SPDX-License-Identifier: BUSL-1.1
#
# Refuse to publish a commit that is on neither main nor a support branch.
#
# A tag can point at any commit, and a manual run can start from any branch. A
# release cut from a topic branch holds a state that is in no release line: the
# next release of that line does not contain it.
#
# The release branches are main and every v<major> branch, so a new support
# branch needs no change here. A branch such as version/... or v13-something is
# not a release branch.
#
# Inputs (environment):
#   REPO            owner/name
#   SHA             the commit being published
#   RETRY_SECONDS   wait before the first retry of an API call (default 5)
#
# Requires gh. Exits non-zero, with an ::error::, when the commit is on no
# release branch or when that could not be determined.
set -euo pipefail

: "${REPO:?REPO is required}"
: "${SHA:?SHA is required}"
RETRY_SECONDS="${RETRY_SECONDS:-5}"

# gh with retries, so that a transient API failure does not stop a release.
# stderr goes to the log and never into the response.
api() {
  local out attempt delay=$RETRY_SECONDS
  for attempt in 1 2 3; do
    if out=$(gh api "$@"); then
      printf '%s\n' "$out"
      return 0
    fi
    echo "GitHub API call failed (attempt ${attempt})" >&2
    [ "$attempt" -eq 3 ] || sleep "$delay"
    delay=$((delay * 2))
  done
  return 1
}

# "<branch> <commit>" of each release branch: main, then the newest major first.
release_branches() {
  local main versions
  main=$(api "repos/${REPO}/git/ref/heads/main" --jq '"main \(.object.sha)"') || return 1
  versions=$(api --paginate "repos/${REPO}/git/matching-refs/heads/v" \
    --jq '.[] | select(.ref | test("^refs/heads/v[0-9]+$")) | "\(.ref | ltrimstr("refs/heads/")) \(.object.sha)"') || return 1
  printf '%s\n' "$main"
  printf '%s\n' "$versions" | sort -rV
}

branches=$(release_branches) || {
  echo "::error::Could not list the release branches of ${REPO}."
  exit 1
}

checked=""
while read -r branch tip; do
  [ -n "$branch" ] || continue
  # `behind` and `identical` mean that the branch contains the commit.
  status=$(api "repos/${REPO}/compare/${tip}...${SHA}" --jq .status) || {
    echo "::error::Could not compare ${SHA} with ${branch}."
    exit 1
  }
  case "$status" in
    behind|identical)
      echo "::notice::${SHA} is on ${branch}"
      exit 0
      ;;
  esac
  checked="${checked:+$checked, }${branch}"
done <<<"$branches"

echo "::error::${SHA} is on none of the release branches (${checked}). Merge it into one of them, then tag or run from the commit on that branch."
exit 1
