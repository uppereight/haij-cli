---
name: release
description: Cut a haij-cli release with one command when the maintainer asks for one ("release", "cut a release", "release 0.14.0", "do release"). Runs scripts/cut-release.sh, which checks, tags, waits for the build, verifies, merges the formula PR and optionally installs the binary. Never run it unasked.
---

# Release haij-cli

A release is the maintainer's decision. Run this only when they ask for one in
this conversation; approval of an earlier release does not carry over.

## Run it

```bash
HAIJ_REPO_DIR=<absolute path of the haij checkout> \
TMPDIR=<your scratch directory> \
HAIJ_RELEASE_INSTALL=<install path, if the maintainer gave you one> \
  scripts/cut-release.sh [version]
```

- No version: the next patch after the last `v*` tag. Give one for a minor or
  major (`scripts/cut-release.sh 0.14.0`). 0.14.0 drops `--legacy-envelope`
  (#41); `.github/release-notes.md` carries its breaking-change note, to be
  emptied after 0.14.0 is out.
- It takes about five minutes. Run it with a long timeout or in the
  background, and do not start other git work in this checkout meanwhile.
- `--dry-run` runs only the preflight and the checks.
- `HAIJ_REPO_DIR` must be absolute. A relative path makes the parity tests
  skip silently, and the script refuses one.

It releases `origin/main` as it is. Open PRs are listed, never merged: if the
maintainer said "merge it and release", merge those PRs first (check each is
green and mergeable), wait for main's CI, then run the script.

## Report

Pass on the script's last block: the version, the commit, the release URL, the
formula PR and what the binary prints. Say where the binary was installed, if
it was. Do not say the maintainer's own `haij` is updated unless you checked
that it runs the installed file.

## When it stops

The script stops at the first failure and says which step failed.

- **Before step 3 (tag):** nothing was published. Fix the cause and run it
  again.
- **After the tag was pushed:** never tag again. Fix the cause, then run it
  again with the same version and `--resume`. It takes the pushed tag's
  commit, skips the checks and the tag, and finishes the build wait,
  verification, formula PR (reused if open, skipped if main has it already)
  and install. Say in the report that it was resumed, and why.
