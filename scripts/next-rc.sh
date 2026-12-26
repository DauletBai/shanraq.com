#!/usr/bin/env bash
# Resolve one immutable tag for an already tested main commit.
# stdout is the tag (or empty when superseded). No credentials are printed.
set -euo pipefail
sha=${1:?expected a tested commit}
[[ "$sha" =~ ^[0-9a-f]{40}$ ]] && [[ "$(git rev-parse HEAD)" == "$sha" ]] || exit 1
refs=$(git ls-remote origin refs/heads/main 'refs/tags/v*')
head=
existing=
highest=0
while read -r commit ref; do
  if [[ "$ref" == refs/heads/main ]]; then
    head=$commit
    continue
  fi
  tag=${ref#refs/tags/}
  tag=${tag%'^{}'}
  if [[ "$tag" =~ ^v0\.1\.0-rc\.([1-9][0-9]*)$ ]]; then
    n=${BASH_REMATCH[1]}
    if (( n > highest )); then highest=$n; fi
    if [[ "$commit" == "$sha" ]]; then existing=$tag; fi
  elif [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ || "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-rc\. ]]; then
    echo "Automatic RC series stopped at $tag. Review the release line." >&2
    exit 0
  fi
done <<< "$refs"
[[ -n "$head" && "$highest" -gt 0 ]] || exit 1
if [[ "$head" != "$sha" ]]; then
  echo "Skipped superseded main commit." >&2
  exit 0
fi
if [[ -n "$existing" ]]; then
  echo "$existing"
  exit 0
fi
tag="v0.1.0-rc.$((highest+1))"
# Never force a tag. A concurrent release must win or fail visibly.
git push origin "$sha:refs/tags/$tag" >&2
echo "$tag"
