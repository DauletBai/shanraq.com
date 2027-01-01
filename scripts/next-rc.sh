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
    if [[ "$commit" == "$sha" ]]; then
      if [[ -n "$existing" && "$existing" != "$tag" ]]; then
        echo 'Multiple candidate tags point to the same commit.' >&2
        exit 1
      fi
      existing=$tag
    fi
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
tag="v0.1.0-rc.$((highest+1))"
if [[ -n "$existing" ]]; then
  if [[ "$existing" != "v0.1.0-rc.$highest" ]]; then
    echo 'Refusing to reuse a superseded candidate.' >&2
    exit 1
  fi
  tag=$existing
fi
# Validate the tested commit, even if the runner's working files changed.
advertised=$(git show "$sha:cmd/site/discovery.go" | sed -n 's/^const goVersion = "\(.*\)"$/\1/p')
# Website and README updates can keep the current published module. Compare the entire
# tree with the remote tag, not just the last commit in a multi-commit push.
if [[ -z "$existing" && "$advertised" == "v0.1.0-rc.$highest" ]]; then
  git fetch -q --no-tags origin "refs/tags/$advertised"
  base=$(git rev-parse 'FETCH_HEAD^{commit}')
  # The catalog and the benchmark generator embed site labels. Allow the display
  # spelling change, retaining the module guard for every other byte.
  site_copy_only() {
    local file
    for file in examples/catalog/menu/menu.go examples/catalog/menu/discovery.html scripts/perf/crud/snapshot.py; do
      git diff --quiet "$base" "$sha" -- "$file" && continue
      [[ $(git ls-tree "$base" -- "$file" | cut -d' ' -f1) == 100644 &&
         $(git ls-tree "$sha" -- "$file" | cut -d' ' -f1) == 100644 ]] || return 1
      git show "$sha:$file" | sed "s/Shan\\\\'raq/Shanraq/g;s/Shan'raq/Shanraq/g;s/Shan&#39;raq/Shanraq/g" |
        cmp -s - <(git show "$base:$file") || return 1
    done
  }
  site_proof_ignores_only() {
    git diff --quiet "$base" "$sha" -- .gitignore && return 0
    [[ $(git ls-tree "$base" -- .gitignore | cut -d' ' -f1) == 100644 &&
       $(git ls-tree "$sha" -- .gitignore | cut -d' ' -f1) == 100644 ]] || return 1
    # Only the site's three proof-file patterns may accompany an unchanged Go RC.
    git show "$base:.gitignore" | sed '/^\*\.local$/a\
search-verification/\
BingSiteAuth.xml\
yandex_*.html
' | cmp -s - <(git show "$sha:.gitignore")
  }
  if site_copy_only && site_proof_ignores_only &&
     git show "$base:cmd/site/discovery.go" | grep -Fx "const goVersion = \"$advertised\"" >/dev/null &&
     git diff --quiet "$base" "$sha" -- . ':(exclude)cmd/site/**' ':(exclude)README.md' \
       ':(exclude).gitignore' ':(exclude)docs/ecosystem.md' ':(exclude)scripts/package-blood.py' \
       ':(exclude,glob)blood/**/*.blood' ':(exclude,glob)blood/**/README.md' \
       ':(exclude)blood/LICENSE' ':(exclude)blood/Makefile' ':(exclude)blood/.gitignore' \
       ':(exclude)examples/catalog/menu/menu.go' ':(exclude)examples/catalog/menu/discovery.html' \
       ':(exclude)scripts/perf/crud/snapshot.py' \
       ':(exclude)scripts/next-rc.sh' ':(exclude)scripts/test-next-rc.sh'; then
    echo "Website, documentation or Blood update only. Keeping $advertised." >&2
    exit 0
  fi
fi
if [[ "$advertised" != "$tag" ]]; then
  echo "Expected $tag but the site advertises $advertised. Update the release references." >&2
  exit 1
fi
if ! size=$(git cat-file -s "$sha:docs/releases/$tag.md" 2>/dev/null) || [[ "$size" == 0 ]]; then
  echo "Missing release notes for $tag." >&2
  exit 1
fi
# Never force a tag. A concurrent release must win or fail visibly.
if [[ -z "$existing" ]]; then
  git push origin "$sha:refs/tags/$tag" >&2
fi
echo "$tag"
