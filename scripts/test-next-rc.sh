#!/usr/bin/env bash
# Exercise the tagger with a local bare remote only.
set -euo pipefail
script="$(cd "$(dirname "$0")" && pwd)/next-rc.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export GIT_ALLOW_PROTOCOL=file GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
git init -q --bare "$tmp/origin"
git init -q -b main "$tmp/work"
cd "$tmp/work"
git config user.name Test
git config user.email test@example.org
git remote add origin "$tmp/origin"
git commit -qm initial --allow-empty
git tag -a v0.1.0-rc.9 -m previous
git commit -qm candidate --allow-empty
git push -q origin main --tags
sha=$(git rev-parse HEAD)
for attempt in 1 2; do
  got=$(bash "$script" "$sha")
  [[ "$got" == v0.1.0-rc.10 ]]
done
[[ "$(git ls-remote origin refs/tags/v0.1.0-rc.10 | cut -f1)" == "$sha" ]]
git commit -qm newer --allow-empty
git push -q origin main
newer=$(git rev-parse HEAD)
git checkout -q --detach "$sha"
got=$(bash "$script" "$sha")
[[ -z "$got" ]]
git checkout -q --detach "$newer"
git tag v0.1.0
git push -q origin refs/tags/v0.1.0
got=$(bash "$script" "$newer")
[[ -z "$got" ]]
[[ -z "$(git ls-remote origin refs/tags/v0.1.0-rc.11)" ]]
echo 'Release tag checks passed'
