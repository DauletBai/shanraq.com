# Release candidate automation

A push to main in DauletBai/shanraq.com can publish an immutable Go module
version. Review changes before merging. The public tag can be downloaded
even while the GitHub release and native kits are still in draft.

- All three test jobs and six native kits must pass. If a runner is cancelled,
  retry the failed jobs on the same commit. Pull requests, forks, manual
  workflow dispatches and other branches do not mint tags.
- The serialized tag job checks the remote main tip, skips superseded builds,
  and reuses a tag already pointing at that commit. It increments the highest
  v0.1.0-rc.N number. A conflicting push fails without moving the existing tag.
  The first stable release or another RC series stops this numbering policy.
- The same workflow requests the version from the Go proxy, installs the
  versioned CLI, checks the package symbols and verifies the default page
  at [pkg.go.dev](https://pkg.go.dev/shanraq.com). A separate job builds and
  attests native archives and prepares a draft for review.
- A manually pushed release tag still follows the tag workflow. The Actions
  token needs permission to create the tag under repository rules.
- Indexing is asynchronous. If a page is pending, retry the documentation
  job for the same tag. If main has advanced, check the version-specific link
  and the newer run. Never move or reuse a published version for changed code.

See [Go module publication](https://go.dev/doc/modules/publishing) and
[the package index](https://pkg.go.dev/about). This workflow does not deploy
the website or change installed applications.
