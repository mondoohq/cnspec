#!/usr/bin/env bats
# Tests for .github/scripts/verify-branch.sh
#
# gh is replaced by a stub on PATH. It answers from fixtures under $STUB and
# runs the script's own --jq expressions with jq:
#
#   heads            "<branch> <tip>" lines, every branch of the repository
#   status/<tip>     compare status of the commit against that tip
#   failures         number of API calls that fail before the stub answers

setup() {
  SCRIPT="$BATS_TEST_DIRNAME/../verify-branch.sh"
  STUB="$BATS_TEST_TMPDIR/stub"
  mkdir -p "$STUB/status" "$STUB/bin"

  cat >"$STUB/bin/gh" <<'GH'
#!/usr/bin/env bash
left=$(cat "$STUB/failures" 2>/dev/null || echo 0)
if [ "$left" -gt 0 ]; then
  echo $((left - 1)) >"$STUB/failures"
  echo "gh: Bad Gateway (HTTP 502)" >&2
  exit 1
fi
shift
[ "$1" = "--paginate" ] && shift
url=$1; filter=$3
heads() { jq -Rn '[inputs | split(" ") | {ref: ("refs/heads/" + .[0]), object: {sha: .[1]}}]' <"$STUB/heads"; }
case "$url" in
  */git/ref/heads/main) heads | jq '.[] | select(.ref == "refs/heads/main")' ;;
  */git/matching-refs/heads/v) heads | jq '[.[] | select(.ref | startswith("refs/heads/v"))]' ;;
  */compare/*...commit)
    tip=${url##*/compare/}; tip=${tip%...commit}
    echo "$tip" >>"$STUB/compared"
    printf '{"status":"%s"}' "$(cat "$STUB/status/$tip")"
    ;;
  *) echo "stub: unexpected $url" >&2; exit 1 ;;
esac | jq -r "$filter"
GH
  chmod +x "$STUB/bin/gh"

  export PATH="$STUB/bin:$PATH" STUB
  export REPO=mondoohq/example SHA=commit RETRY_SECONDS=0

  printf '%s\n' 'main m' 'topic t' 'v9 n' 'v13 s' 'v13-topic x' 'version/bump y' >"$STUB/heads"
  echo diverged >"$STUB/status/m"
  echo diverged >"$STUB/status/s"
  echo ahead >"$STUB/status/n"
}

@test "a commit on main passes" {
  echo behind >"$STUB/status/m"
  run bash "$SCRIPT"
  [ "$status" -eq 0 ]
  [[ "$output" == *"commit is on main"* ]]
}

@test "the newest commit of main passes" {
  echo identical >"$STUB/status/m"
  run bash "$SCRIPT"
  [ "$status" -eq 0 ]
}

@test "a commit on a support branch passes" {
  echo behind >"$STUB/status/s"
  run bash "$SCRIPT"
  [ "$status" -eq 0 ]
  [[ "$output" == *"commit is on v13"* ]]
}

@test "a commit that no release branch contains is refused" {
  run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"none of the release branches (main, v13, v9)"* ]]
}

@test "only main and v<major> are release branches" {
  # Status files for the other branches would let the commit pass.
  for tip in t x y; do echo behind >"$STUB/status/$tip"; done
  run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [ "$(tr '\n' ' ' <"$STUB/compared")" = "m s n " ]
}

@test "a repository without support branches checks main" {
  echo 'main m' >"$STUB/heads"
  echo behind >"$STUB/status/m"
  run bash "$SCRIPT"
  [ "$status" -eq 0 ]
}

@test "a failed API call is retried" {
  echo behind >"$STUB/status/m"
  echo 2 >"$STUB/failures"
  run bash "$SCRIPT"
  [ "$status" -eq 0 ]
}

@test "an API outage refuses and names the reason" {
  echo behind >"$STUB/status/m"
  echo 99 >"$STUB/failures"
  run bash "$SCRIPT"
  [ "$status" -eq 1 ]
  [[ "$output" == *"Could not list the release branches"* ]]
}
