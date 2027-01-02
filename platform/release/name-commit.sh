#!/bin/sh
# Makes sure that a branch points at the commit a release is built from:
#   release/name-commit.sh VERSION COMMIT
#
# GitHub refuses a release that a workflow makes on a commit when that commit
# changes a workflow file and no branch or tag points at it ("HTTP 403:
# Resource not accessible by integration"). v3 moves on after a commit was
# signed, so the signed commit is often such a commit. This looks for a
# branch that ends there, and makes the branch "release-VERSION" when there
# is none. It runs before anything is built, so a refusal costs a minute.
#
# Needs gh, with a token that may write to the repository, and
# GITHUB_REPOSITORY. The branch can be deleted once the release is published:
# its tag names the commit from then on.
set -eu

version="${1:?use: release/name-commit.sh VERSION COMMIT}"
commit="${2:?use: release/name-commit.sh VERSION COMMIT}"
repo="${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is not set}"
printf '%s\n' "$commit" | grep -Eq '^[0-9a-f]{40}$' || { echo "\"$commit\" is not a whole commit." >&2; exit 1; }
printf '%s\n' "$version" | grep -Eq '^3\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$' || { echo "\"$version\" is not a version of IBRAMENU 3." >&2; exit 1; }

heads="$(gh api "repos/$repo/commits/$commit/branches-where-head" --jq '.[].name')" ||
    { echo "Couldn't ask GitHub which branches end at $commit." >&2; exit 1; }
if [ -n "$heads" ]; then
    echo "The commit $commit is named by the branch $(printf '%s\n' "$heads" | head -1)."
    exit 0
fi
branch="release-$version"
if gh api -X POST "repos/$repo/git/refs" -f ref="refs/heads/$branch" -f sha="$commit" >/dev/null 2>&1; then
    echo "Made the branch $branch at $commit."
    exit 0
fi
# The branch is there from an earlier signing of this version: move it.
if gh api -X PATCH "repos/$repo/git/refs/heads/$branch" -f sha="$commit" -F force=true >/dev/null 2>&1; then
    echo "Moved the branch $branch to $commit."
    exit 0
fi
cat >&2 <<END
No branch points at the commit $commit, and this workflow was not allowed to make one.
GitHub would refuse the draft release at the end, so nothing was built.
What to do: make a branch that ends at this commit, for example by pushing
  git push origin $commit:refs/heads/$branch
from a checkout with your own sign-in, then run this job again.
END
exit 1
