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
mkdir -p cmd/site docs/releases examples/catalog/menu
printf '%s\n' '.env' '*.local' 'vendor/' > .gitignore
git add .gitignore
echo '<header>Shanraq</header>' > examples/catalog/menu/menu.go
echo 'See Shanraq' > examples/catalog/menu/discovery.html
git add examples/catalog/menu
printf '%s\n' 'const goVersion = "v0.1.0-rc.9"' > cmd/site/discovery.go
git add cmd/site/discovery.go
git commit -qm initial
git tag -a v0.1.0-rc.9 -m previous
echo 'New guide' > cmd/site/guide.html
git add cmd/site
git commit -qm guide
git push -q origin main --tags
got=$(bash "$script" "$(git rev-parse HEAD)")
[[ -z "$got" ]]
[[ -z "$(git ls-remote origin refs/tags/v0.1.0-rc.10)" ]]
echo '# Quick start' > README.md
git add README.md
git commit -qm readme
git push -q origin main
got=$(bash "$script" "$(git rev-parse HEAD)")
[[ -z "$got" ]]
[[ -z "$(git ls-remote origin refs/tags/v0.1.0-rc.10)" ]]
mkdir -p blood/core/src
echo 'namespace demo' > blood/core/src/demo.blood
echo "<header>Shan'raq</header>" > examples/catalog/menu/menu.go
echo 'See Shan&#39;raq' > examples/catalog/menu/discovery.html
git add blood examples/catalog/menu
git commit -qm blood
git push -q origin main
got=$(bash "$script" "$(git rev-parse HEAD)")
[[ -z "$got" ]]
[[ -z "$(git ls-remote origin refs/tags/v0.1.0-rc.10)" ]]
printf '%s\n' '.env' '*.local' 'search-verification/' 'BingSiteAuth.xml' 'yandex_*.html' 'vendor/' > .gitignore
git commit -qam site-proofs
git push -q origin main
got=$(bash "$script" "$(git rev-parse HEAD)")
[[ -z "$got" && -z "$(git ls-remote origin refs/tags/v0.1.0-rc.10)" ]]
echo '*.go' >> .gitignore
git commit -qam unrelated-ignore
git push -q origin main
if bash "$script" "$(git rev-parse HEAD)" 2>"$tmp/error"; then exit 1; fi
grep -Fq 'Expected v0.1.0-rc.10' "$tmp/error"
git restore --source=HEAD~1 -- .gitignore
git commit -qam restore-ignores
# Any additional catalog edit must still trigger the Go version check.
echo 'func extra() {}' >> examples/catalog/menu/menu.go
git commit -qam module-change
git push -q origin main
if bash "$script" "$(git rev-parse HEAD)" 2>"$tmp/error"; then exit 1; fi
grep -Fq 'Expected v0.1.0-rc.10' "$tmp/error"
git restore --source=HEAD~1 -- examples/catalog/menu/menu.go
git commit -qam restore-copy
# A site change after a module change must not hide a stale module version.
echo 'package example' > example.go
git add example.go
git commit -qm stale
echo 'More guides' >> cmd/site/guide.html
git commit -qam followup
git push -q origin main --tags
reject_tag() {
  if bash "$script" "$(git rev-parse HEAD)" 2>"$tmp/error"; then exit 1; fi
  grep -Fq "$1" "$tmp/error"
  [[ -z "$(git ls-remote origin refs/tags/v0.1.0-rc.10)" ]]
}
printf '%s\n' 'const goVersion = "v0.1.0-rc.10"' > cmd/site/discovery.go
reject_tag 'Expected v0.1.0-rc.10'
git commit -qam missing-notes
git push -q origin main
echo '# Test' > docs/releases/v0.1.0-rc.10.md
reject_tag 'Missing release notes'
git add docs/releases
git commit -qm candidate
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
# A rerun must validate the same version and notes even for an existing tag.
git init -q --bare "$tmp/retry"
git remote set-url origin "$tmp/retry"
git push -q origin main "$newer:refs/tags/v0.1.0-rc.11"
reject_tag 'Expected v0.1.0-rc.11'
git push -q origin "$sha:refs/tags/v0.1.0-rc.12"
reject_tag 'Refusing to reuse a superseded candidate'
git push -q origin "$newer:refs/tags/v0.1.0-rc.13"
reject_tag 'Multiple candidate tags'
echo 'Release tag checks passed'
