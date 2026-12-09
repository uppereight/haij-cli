#!/usr/bin/env bash
# Cuts a release of haij from origin/main, start to finish:
#
#   1. preflight  origin/main's commit, the next version, CI green on that
#                 commit, the tag free; open PRs are listed, not merged
#   2. checks     gofmt, go vet, the full suite and the live field-type spec
#                 check, on exactly the commit being tagged (a temporary
#                 worktree), with a haij checkout for the parity tests
#   3. tag        an annotated v<version> on that commit, pushed
#   4. build      waits for .github/workflows/release.yml to publish it
#   5. verify     the release's SHA256SUMS against this machine's archive,
#                 the formula's four checksums and version, and the
#                 binary's --version
#   6. formula    a PR committing the release's haij.rb as Formula/haij.rb,
#                 merged once its CI is green
#   7. install    optional: the verified binary copied to $HAIJ_RELEASE_INSTALL
#                 (temp name, then mv, so a running copy is replaced, not
#                 rewritten)
#
# It never merges any PR but the formula one, and never releases a commit
# that is not origin/main. A release is the maintainer's decision: run it
# when they ask for one.
#
#   scripts/cut-release.sh                # next patch version
#   scripts/cut-release.sh 0.14.0         # a given version
#   scripts/cut-release.sh --dry-run      # steps 1 and 2 only
#   scripts/cut-release.sh 0.13.6 --resume
#                                         # after a stop past step 3: take
#                                         # the pushed tag's commit, skip
#                                         # steps 2 and 3, finish the rest
#                                         # (a merged formula is skipped)
#
# Environment:
#   HAIJ_REPO_DIR         absolute path of a haij checkout for the parity
#                         tests (default: ../haij beside this repo). Its
#                         origin/main is used as it is: fetch it first.
#   HAIJ_NO_PARITY=1      release without the parity tests (not advised)
#   HAIJ_RELEASE_INSTALL  file to install the verified binary to (step 7)
#   TMPDIR                where the worktree and downloads go
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

dry_run=0
resume=0
version=""
fail_usage=0
for a in "$@"; do
  case "$a" in
    --dry-run) dry_run=1 ;;
    --resume) resume=1 ;;
    -h|--help) sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'; exit 0 ;;
    -*) fail_usage=1; echo "cut-release: unknown flag $a" >&2 ;;
    v*) version=${a#v} ;;
    *) version=$a ;;
  esac
done

[[ $fail_usage == 0 ]] || exit 2
if [[ $resume == 1 && ( -z $version || $dry_run == 1 ) ]]; then
  echo "cut-release: --resume needs the version whose tag was pushed, and no --dry-run" >&2
  exit 2
fi

step() { printf '\n==> %s\n' "$*"; }
fail() { printf 'cut-release: %s\n' "$*" >&2; exit 1; }

for tool in git gh go shasum tar; do
  command -v "$tool" >/dev/null || fail "$tool is not on PATH"
done

# ---- 1. preflight -----------------------------------------------------------
step "1/7 preflight"
git fetch -q origin main --tags
sha=$(git rev-parse origin/main)
short=${sha:0:7}
last=$(git tag --list 'v*' --sort=-v:refname | head -1)
if [[ -z $version ]]; then
  [[ $last =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)$ ]] || fail "cannot bump the last tag '$last'; give a version"
  version="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.$((BASH_REMATCH[3] + 1))"
fi
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || fail "version '$version' is not semver"
tag="v$version"
if [[ $resume == 1 ]]; then
  git ls-remote --exit-code --tags origin "refs/tags/$tag" >/dev/null 2>&1 || fail "--resume: $tag is not on origin; run without --resume"
  sha=$(git rev-list -n 1 "$tag")
  short=${sha:0:7}
  last=$(git tag --list 'v*' --sort=-v:refname | grep -v -x "$tag" | head -1)
  echo "resuming:   $tag, tagged on $short; steps 2 and 3 are skipped"
else
  git rev-parse -q --verify "refs/tags/$tag" >/dev/null && fail "$tag exists already (after a stop past step 3, add --resume)"
  git ls-remote --exit-code --tags origin "refs/tags/$tag" >/dev/null 2>&1 && fail "$tag exists on origin already (after a stop past step 3, add --resume)"
fi
echo "release:    $tag (last: ${last:-none})"
echo "commit:     $short  $(git log -1 --format=%s "$sha")"
echo "since last: $(git rev-list --count "${last:-$sha}..$sha") commits"
if [[ -n $last ]]; then
  git log --format='            %s' --no-merges "$last..$sha" | head -20 || true
fi

ci=$(gh run list --workflow ci.yml --commit "$sha" --limit 20 --json conclusion,event \
  --jq '[.[] | select(.event == "push")][0].conclusion // ""')
[[ $ci == success ]] || fail "CI on $short is '${ci:-not run}', not success; wait for it or fix main first"
echo "main CI:    success"

open=$(gh pr list --state open --json number,title --jq '.[] | "            #\(.number) \(.title)"')
if [[ -n $open ]]; then
  echo "open PRs (not in this release; merge them first if they belong in it):"
  echo "$open"
fi

# ---- 2. checks on the exact commit --------------------------------------------
step "2/7 checks on $short"
work=$(mktemp -d "${TMPDIR:-/tmp}/haij-release.XXXXXX")
cleanup() {
  git -C "$root" worktree remove --force "$work/src" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
git worktree add -q --detach "$work/src" "$sha"

if [[ $resume == 1 ]]; then
  echo "skipped: they ran before $tag was pushed"
fi
if [[ $resume == 0 ]]; then
  haij_dir=${HAIJ_REPO_DIR:-$(cd "$root/.." && pwd)/haij}
  if [[ ${HAIJ_NO_PARITY:-} != 1 ]]; then
    [[ $haij_dir == /* ]] || fail "HAIJ_REPO_DIR must be absolute (a relative one makes the parity tests skip)"
    [[ -f $haij_dir/app/config/routes.rb ]] || fail "no haij checkout at $haij_dir (set HAIJ_REPO_DIR, or HAIJ_NO_PARITY=1)"
    echo "haij:       $(git -C "$haij_dir" log -1 --format='origin/main %h %cd' origin/main 2>/dev/null)"
  fi

  (
    cd "$work/src"
    bad=$(gofmt -l -s .)
    [[ -z $bad ]] || { echo "$bad"; fail "gofmt -s lists files"; }
    go vet ./...
    if [[ ${HAIJ_NO_PARITY:-} == 1 ]]; then
      CGO_ENABLED=0 go test -count=1 ./... >/dev/null
    else
      HAIJ_REPO_DIR=$haij_dir CGO_ENABLED=0 go test -count=1 ./... >/dev/null
      out=$(HAIJ_REPO_DIR=$haij_dir CGO_ENABLED=0 go test -count=1 -v \
        -run 'TestFieldTypesMatchHaij|TestFieldsHelpListsHaijTypes|TestSnapshotMatchesRuby' ./internal/... 2>&1)
      if echo "$out" | grep -q -- '--- SKIP'; then
        echo "$out" | grep -- '--- SKIP'
        fail "a parity test skipped"
      fi
    fi
    out=$(HAIJ_OPENAPI_URL=https://app.haij.eu/openapi.yaml go test -count=1 -v \
      -run 'TestSnapshotMatchesSpec$' ./internal/fieldtypes 2>&1) || { echo "$out"; fail "the field-type snapshot differs from the live spec"; }
    echo "$out" | grep -q -- '--- PASS: TestSnapshotMatchesSpec' || fail "the live spec check did not run"
  ) || exit 1
  echo "gofmt, vet, suite, parity and live spec: pass"
fi

if [[ $dry_run == 1 ]]; then
  step "dry run: would tag $tag on $short; stopping"
  exit 0
fi

# ---- 3. tag -------------------------------------------------------------------
step "3/7 tag $tag on $short"
if [[ $resume == 1 ]]; then
  echo "skipped: $tag is on origin"
else
  git tag -a "$tag" -m "haij $version" "$sha"
  git push -q origin "refs/tags/$tag"
fi

# ---- 4. build -----------------------------------------------------------------
step "4/7 release build"
run=""
for _ in $(seq 1 30); do
  run=$(gh run list --workflow release.yml --limit 10 --json databaseId,headBranch \
    --jq "[.[] | select(.headBranch == \"$tag\")][0].databaseId // \"\"")
  [[ -n $run ]] && break
  sleep 5
done
[[ -n $run ]] || fail "no release run started for $tag"
gh run watch "$run" --exit-status --interval 15 >/dev/null || fail "release run $run failed: gh run view $run --log-failed"
echo "release run $run: success"

# ---- 5. verify ----------------------------------------------------------------
step "5/7 verify the release"
os=$(uname -s | tr '[:upper:]' '[:lower:]')
case $(uname -m) in arm64|aarch64) arch=arm64 ;; x86_64|amd64) arch=amd64 ;; *) fail "unknown arch $(uname -m)" ;; esac
archive="haij-$version-$os-$arch.tar.gz"
dl="$work/dl"
mkdir -p "$dl/x"
gh release download "$tag" -D "$dl" -p SHA256SUMS -p haij.rb -p "$archive"
(cd "$dl" && shasum -a 256 -c SHA256SUMS --ignore-missing >/dev/null) || fail "$archive does not match SHA256SUMS"
for target in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
  sum=$(awk -v f="haij-$version-$target.tar.gz" '$2 == f {print $1}' "$dl/SHA256SUMS")
  [[ -n $sum ]] || fail "SHA256SUMS has no $target archive"
  grep -q "$sum" "$dl/haij.rb" || fail "haij.rb lacks the $target checksum"
done
grep -q "version \"$version\"" "$dl/haij.rb" || fail "haij.rb is not version $version"
tar -xzf "$dl/$archive" -C "$dl/x"
got=$("$dl/x/haij" --version)
[[ $got == "haij $version ($short)"* ]] || fail "binary says '$got'"
echo "checksums, formula and binary: $got"

# ---- 6. formula ---------------------------------------------------------------
step "6/7 formula PR"
branch="formula/$tag"
git fetch -q origin main
pr=""
if git show origin/main:Formula/haij.rb | grep -q "version \"$version\""; then
  echo "skipped: Formula/haij.rb on main is $version already"
else
  pr=$(gh pr list --state open --head "$branch" --json url --jq '.[0].url // ""')
  if [[ -z $pr ]]; then
    (
      cd "$work/src"
      git checkout -q -B "$branch" origin/main
      cp "$dl/haij.rb" Formula/haij.rb
      git add Formula/haij.rb
      git commit -q -m "Formula: haij $version"
      git push -q -f -u origin "$branch"
    )
    pr=$(gh pr create --base main --head "$branch" --title "Formula: haij $version" \
      --body "The Homebrew formula for $tag, the \`haij.rb\` attached to the release. Its four sha256 sums match the release's SHA256SUMS.")
  fi
  echo "$pr"
  # CI takes a few seconds to register; until then gh says "no checks".
  for _ in $(seq 1 30); do
    if out=$(gh pr checks "$pr" 2>&1); then break; fi
    [[ $out == *"no checks"* ]] || break
    sleep 10
  done
  gh pr checks "$pr" --watch --interval 15 >/dev/null || fail "formula PR checks failed: $pr"
  gh pr merge "$pr" --merge >/dev/null
  [[ $(gh pr view "$pr" --json state --jq .state) == MERGED ]] || fail "formula PR $pr did not merge"
  git push -q origin --delete "$branch" 2>/dev/null || true
  git -C "$work/src" checkout -q --detach
  git branch -D "$branch" >/dev/null 2>&1 || true
  echo "merged"
fi

# ---- 7. install ---------------------------------------------------------------
step "7/7 install"
if [[ -n ${HAIJ_RELEASE_INSTALL:-} ]]; then
  dest=$HAIJ_RELEASE_INSTALL
  mkdir -p "$(dirname "$dest")"
  cp "$dl/x/haij" "$dest.tmp.$$"
  chmod 755 "$dest.tmp.$$"
  mv -f "$dest.tmp.$$" "$dest"
  echo "$dest: $("$dest" --version)"
else
  echo "skipped (HAIJ_RELEASE_INSTALL not set)"
fi

step "released $tag"
echo "commit:   $sha"
echo "release:  $(gh release view "$tag" --json url --jq .url)"
echo "formula:  ${pr:-already on main} (merged)"
echo "binary:   $got"
