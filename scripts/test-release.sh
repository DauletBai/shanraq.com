#!/usr/bin/env bash
# Rebuild a native kit or rehearse a candidate in a disposable local clone.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
work=$(mktemp -d "${TMPDIR:-/tmp}/shanraq-release.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off APP_ENV=development
unset RELEASE_VERSION GOROOT
commit=$(git rev-parse HEAD)
version=dev-${commit:0:12}
targets=(-host)
if [[ $# -gt 0 ]]; then
  if [[ $# != 1 || $1 != --candidate || ! ${CANDIDATE:-} =~ ^v[01]\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-rc\.[1-9][0-9]*$ ]]; then
    echo "Expected make candidate CANDIDATE=v0.1.0-rc.2" >&2
    exit 2
  fi
  version=$CANDIDATE
  dest="$root/bin/candidates/$commit/$version"
  if [[ -n $(git status --porcelain) || -e $dest || -L $dest || ! -s docs/releases/$version.md ]]; then
    echo "Candidate needs a clean checkout, release notes and a new output directory." >&2
    exit 1
  fi
  if git show-ref --verify --quiet "refs/tags/$version" && [[ $(git rev-parse "refs/tags/$version^{commit}") != "$commit" ]]; then
    echo "The candidate tag already points to another commit." >&2
    exit 1
  fi
  # The release builder requires a real tag. Never change the maintainer's refs.
  git clone -q --no-tags --no-checkout --no-hardlinks "$root" "$work/source"
  cd "$work/source"
  git checkout -q --detach "$commit"
  git tag --no-sign "$version" "$commit"
  export RELEASE_VERSION=$version
  targets=(-host=false)
fi
for pass in first second; do
  go run ./internal/release "${targets[@]}" -out "$work/$pass"
done
kit="$work/first/$version"
cmp "$kit/SHA256SUMS" "$work/second/$version/SHA256SUMS"
(
  cd "$kit"
  if command -v sha256sum >/dev/null; then
    sha256sum --check SHA256SUMS
  else
    shasum -a 256 -c SHA256SUMS
  fi
  grep -Fq "\"version\": \"$version\"" manifest.json
  grep -Fq "\"commit\": \"$commit\"" manifest.json
  if [[ -n ${RELEASE_VERSION:-} ]]; then
    for os in darwin linux windows; do
      for arch in amd64 arm64; do
        archive="shanraq-$version-$os-$arch.zip"
        unzip -tq "$archive"
        unzip -p "$archive" shanraq/LICENSE | cmp - "$root/LICENSE"
        unzip -p "$archive" "shanraq/docs/releases/$version.md" | cmp - "$root/docs/releases/$version.md"
      done
    done
  fi
  unzip -q "shanraq-$version-$(go env GOOS)-$(go env GOARCH).zip" -d "$work/unpacked"
)
cmp LICENSE "$work/unpacked/shanraq/LICENSE"
cd "$work/unpacked/shanraq"
cli="$PWD/bin/shnrq"
"$cli" version -json > "$work/version"
grep -Fq "\"version\":\"$version\"" "$work/version"
grep -Fq "\"revision\":\"$commit\"" "$work/version"
"$cli" new ../shop example.com/shop
cd ../shop
"$cli" resource products name:string
"$cli" check
echo "Reproducible kit and offline starter passed."
if [[ -n ${RELEASE_VERSION:-} ]]; then
  mkdir -p "$(dirname "$dest")"
  mv "$kit" "$dest"
  echo "Local rehearsal passed. Review the kits in $dest"
fi
