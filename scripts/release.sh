#!/bin/sh
set -eu

usage() {
	echo "usage: scripts/release.sh VERSION [--yes]"
	echo "  VERSION like 0.5.0, or 0.5.0-beta.1 for a test release only beta testers get"
	exit 1
}

[ $# -ge 1 ] || usage
v="${1#v}"
yes="${2:-}"
echo "$v" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' || usage

cd "$(dirname "$0")/.."

if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
	echo "Commit or discard your changes first:"
	git status --short --untracked-files=no
	exit 1
fi
if git rev-parse -q --verify "refs/tags/v$v" >/dev/null || git ls-remote --exit-code --tags origin "v$v" >/dev/null 2>&1; then
	echo "v$v is already released. Pick a higher version."
	exit 1
fi

old=$(sed -n 's/^VERSION := //p' Makefile)
branch=$(git rev-parse --abbrev-ref HEAD)
kind="release"
case "$v" in *-*) kind="beta release (only servers with beta updates turned on get it)" ;; esac

echo "Current version: $old"
echo "New version:     $v ($kind)"
echo "Branch:          $branch"
echo "This publishes a public GitHub release that BlockHost servers and apps install from."
if [ "$yes" != "--yes" ]; then
	printf "Continue? [y/N] "
	read -r answer
	[ "$answer" = "y" ] || [ "$answer" = "Y" ] || { echo "Cancelled."; exit 1; }
fi

sed -i "s/^VERSION := .*/VERSION := $v/" Makefile
sed -i "0,/^version = \".*\"/s//version = \"$v\"/" app/Cargo.toml
sed -i "/^name = \"blockhost-ui\"$/{n;s/^version = \".*\"/version = \"$v\"/}" app/Cargo.lock
sed -i "s/^var version = \".*\"/var version = \"$v\"/" daemon/main.go

grep -q "^VERSION := $v$" Makefile
grep -q "^version = \"$v\"$" app/Cargo.toml
grep -A1 '^name = "blockhost-ui"$' app/Cargo.lock | grep -q "^version = \"$v\"$"
grep -q "^var version = \"$v\"$" daemon/main.go

git add Makefile app/Cargo.toml app/Cargo.lock daemon/main.go
git commit -q -m "Release $v"
git tag -a "v$v" -m "BlockHost $v"
git push -q origin "$branch"
git push -q origin "v$v"

repo=$(git remote get-url origin | sed -E 's#(git@github.com:|https://github.com/)##; s#\.git$##')
echo
echo "Pushed v$v. GitHub is now building it, which takes about 15 minutes."
echo "Progress: https://github.com/$repo/actions"
echo "Release:  https://github.com/$repo/releases/tag/v$v"
echo "When it is published, press Check now in Settings > Updates, on the server or in the Windows app."
