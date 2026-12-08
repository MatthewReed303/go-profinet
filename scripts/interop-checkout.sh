#!/bin/sh
# Puts the profinet-interop checkout the interop images are built from at
# INTEROP_REF and proves it. Usage: scripts/interop-checkout.sh DIR REPO REF PIN
#
# DIR missing: cloned, then pinned. DIR present and PIN=1 (CI): fetched,
# checked out detached at REF and verified, on every attempt, so a
# directory a failed attempt left behind cannot be built from another
# commit. DIR present and PIN not 1 (a developer's own checkout): left as it
# is; its commit is printed and differs from REF only by choice.
#
# REF resolves as a tag, then as a branch of origin (never a local branch,
# which a fetch does not move), then as a commit.
set -eu
dir=$1 repo=$2 ref=$3 pin=${4:-0}

if [ ! -d "$dir" ]; then
	git clone --quiet "$repo" "$dir"
	pin=1
fi

if [ "$pin" != 1 ]; then
	echo "profinet-interop: building $dir as it is, at $(git -C "$dir" rev-parse HEAD) (INTEROP_REF=$ref not enforced)"
	exit 0
fi

git -C "$dir" fetch --quiet --tags --force origin
want=$(git -C "$dir" rev-parse --verify --quiet "refs/tags/$ref^{commit}" ||
	git -C "$dir" rev-parse --verify --quiet "refs/remotes/origin/$ref^{commit}" ||
	git -C "$dir" rev-parse --verify --quiet "$ref^{commit}") || {
	echo "profinet-interop: INTEROP_REF $ref does not resolve in $repo" >&2
	exit 1
}
git -C "$dir" checkout --quiet --force --detach "$want"
git -C "$dir" clean --quiet -fdx
have=$(git -C "$dir" rev-parse HEAD)
if [ "$have" != "$want" ] || ! git -C "$dir" diff --quiet HEAD; then
	echo "profinet-interop: $dir is at $have, not $ref ($want), or has local changes" >&2
	exit 1
fi
echo "profinet-interop: $ref = $have"
