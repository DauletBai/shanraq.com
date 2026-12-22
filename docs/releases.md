# Shanraq release kits

JetHTTP is available on `main`. The v0.1.0-rc.4 kits predate the package.
Use the [source example](jethttp.md#try-the-preview) to evaluate it.

A kit contains the framework source, [MIT license](../LICENSE) and a
prebuilt `bin/shnrq` from the same commit. Each ZIP extracts under
`shanraq/`. Choose `darwin` for macOS,
`linux` for Linux or `windows` for Windows, then `amd64` for x86-64 or
`arm64` for 64-bit Arm. The Windows executable is `bin/shnrq.exe`.

## Verify and use a kit

Download the archive for your platform, `manifest.json` and `SHA256SUMS`
from the same trusted release. Compare the manifest commit with the reviewed
tag. A checksum detects changed bytes. Its value depends on the integrity of
the checksum file. The tag workflow signs the provenance of the six ZIPs, manifest and checksum
list with GitHub artifact attestations. Verify the downloaded files using
an authenticated GitHub CLI before extracting. For example, run the following
commands in a directory containing only the selected files.

```sh
for file in SHA256SUMS manifest.json *.zip; do
  gh attestation verify "$file" --repo DauletBai/shanraq.com --source-ref refs/tags/v0.1.0-rc.2 || exit 1
done
```

Local rehearsals do not create attestations. These attestations cover the
release files and do not sign a native installer.

For example, in a directory containing just those three files on macOS or
Linux, the following commands verify the selected ZIP and the manifest.

```sh
set -e
kit=$(echo shanraq-*.zip)
awk -v file="$kit" '$2 == file || $2 == "manifest.json"' SHA256SUMS > selected.sha256
test "$(wc -l < selected.sha256)" -eq 2
shasum -a 256 -c selected.sha256
unzip "$kit" -d my-release
cd my-release/shanraq
bin/shnrq version -json
bin/shnrq new ../shop example.com/shop
cd ../shop
../shanraq/bin/shnrq check
```

Linux users can also run `sha256sum --check selected.sha256`. On Windows,
compare the output of `Get-FileHash -Algorithm SHA256` for both files with
the corresponding entries before extracting with `Expand-Archive`.

Install Go 1.27.5 or later with `go` and `gofmt` on PATH. The CLI can generate
and check a starter offline. Keep the framework directory in place because
the generated module points to it with a local `replace`. Use `shnrq new
-local /absolute/path/to/shanraq` followed by the directory and module
when working elsewhere.

## Build from a clean framework checkout

Use Git and Go from the repository root. The release builder takes a Git
snapshot of HEAD, builds with CGO disabled and removes local paths with
`-trimpath`. It packages the snapshot with the executable. Archive times
come from the commit. Each run stages its files in a private directory and
renames it into place after all targets succeed. Existing output is preserved.

```sh
make test-release
make release
```

The first command requires Bash, unzip and either sha256sum or shasum. It
builds the host kit twice in separate directories with the same toolchain,
compares their SHA-256 lists, verifies and extracts a kit, checks its version
and generates and tests a products API. Cross-compilation alone does not
test the executable on each target OS.

The second command builds all six ZIPs, a manifest and a checksum list under
`bin/releases/dev-<12-character-commit>/`. Use `go run ./internal/release
-out /path/to/another/directory` to repeat the build without overwriting
the first set. In a generated application, `make release` builds the
[application server](production.md) instead.

## Rehearse a release candidate

Start from a clean, reviewed commit with notes at
`docs/releases/<version>.md`. See the [fourth candidate notes](releases/v0.1.0-rc.4.md).
Run this on a supported macOS or Linux host with Bash, Git, Go, unzip and
either shasum or sha256sum. Allow space for six Go build caches.

```sh
make candidate CANDIDATE=v0.1.0-rc.4
```

The script creates a temporary clone and tags the selected commit only
inside that clone. It builds all six archives twice, compares checksum
lists, tests every ZIP and checks the license and release notes in each.
The native CLI must report the expected version and commit, generate
a starter and pass its checks offline. A successful run retains the
archives, manifest and checksums in `bin/candidates/<commit>/<version>/`.
Existing results are preserved. Nothing is pushed or published.

Before tagging, confirm CI passed on the same commit. Record the OS, CPU,
Go version and results for installation, generation, reload and shutdown
on each target. Keep untested platforms explicit in the release notes.
After the draft build, verify its manifest and compare the checksums with
the local build using the same Go toolchain. Investigate any differences
before publication.

## Go module documentation

Each new version tag runs the Go documentation job after the main checks
and native builds pass. It downloads the exact module through the public Go
proxy with checksum verification and waits for the matching module and readhttp package on
[pkg.go.dev](https://pkg.go.dev/shanraq.com). If indexing takes longer, retry
only that job. Never move or reuse a published tag. Branch changes remain
in development until the next tag. See [Go module publishing](https://go.dev/doc/modules/publishing).

## Review a tagged release

1. Review the tested commit, migration and upgrade instructions, API changes
   and supported Go version. Keep the module path at `shanraq.com` for major
   versions zero and one. A later major version requires a module path review.
2. Choose a new tag such as `v0.1.0` or `v0.1.0-rc.2`. The builder accepts
   `alpha.N`, `beta.N` and `rc.N` with positive sequence numbers. To rehearse
   a tag that already points to HEAD, run `RELEASE_VERSION=v0.1.0-rc.2 make release`.
3. A push of a version tag runs [CI](../.github/workflows/ci.yml). Once
   the checks pass, a separate job builds the kits, verifies the ZIPs and
   checksums, and prepares a GitHub draft using `docs/releases/<version>.md`
   when available. Other tags use generated notes. The draft
   job alone requests write access and verifies each uploaded file against the local build. Branch pushes skip it.
4. Inspect all eight attachments, confirm the commit and version, test the
   kits on target systems and edit the release notes before manual publication.
   Discard incomplete drafts before retrying. Keep published tags immutable.
5. For upgrades, extract alongside the previous kit, update the application's
   local module replacement and run `shnrq check`. Keep the prior kit and
   tested database recovery plan until rollback is no longer needed.
