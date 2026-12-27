# JetHTTP compatibility during the RC series

RC8 is the baseline for the Go API after the Jet Templates migration.
Keep existing callers compiling. Preserve route behavior, documented status
codes, error bodies, request data lifetimes and escaping. Use keyed struct
literals. Upgrade generated applications on a branch and keep your edits.
The CLI and application generators run separately from the server.

## Moving custom pages from RC7

The two generated starters use the framework's view helpers and can be tested
without regeneration. Custom pages that pass template objects directly need
a source change. Use this import for shared layouts.

```go
import template "shanraq.com/jettmpl/layout"
```

Review these seven entry points before building.

| Package | Affected API |
| --- | --- |
| shanraq.com | `HTML` |
| jethttp | `HTML` |
| jethttp/web | `Page`, `DirectPage`, `Render` |
| view | `Parse`, `(*Set).Layout` |

Check custom functions, escaping and error paths on representative pages.
Read the [RC8 upgrade notes](v0.1.0-rc.8.md#upgrading-from-rc7) before
changing a database. Test the actual migration and restore procedure on a copy.

## Reproduce the checks

Use a full Git checkout with release tags, Go as specified in go.mod and
Python 3. The isolated tool in `scripts/apicheck` needs its pinned Go modules
on the first run. The application checks run with module downloads disabled.

```sh
make check-compat
# Include local PostgreSQL tools on PATH to run the database variant.
make check-compat-postgres
```

- Compare exported Go types against RC8 and the latest preceding RC on
  this branch. Include all public library packages. Exclude commands and examples.
  Check the exports of internal packages that define public aliases separately.
  This conservative check also flags unrelated exports in those packages.
  A missing package, load error or incompatible change
  fails the job. New compatible exports are allowed.
- Build released CLI sources from Git tags. Exercise the website and API
  starters with a books resource on RC7 → RC8 and RC8 → candidate. Repeat
  from the preceding RC when newer. Change the module replacement without
  regenerating the application. Run generated tests on both sides.
- Compare the parsed OpenAPI documents, the five CRUD error references
  and the Problem schema. Exercise ten success and failure responses on a
  private JetHTTP listener after each API upgrade. Generate the same RC8
  sales blueprint with both CLIs and compare the resulting development APIs.
- The database variant applies the old CLI's migration, inserts a row,
  switches to the new CLI, adds a nullable column, reruns migrations and
  checks data and identity continuity. It uses a temporary Unix socket and
  a separate database per upgrade.

These checks cover the host platform, the default build tags and sample
applications. They cannot establish behavioral compatibility for every
client, custom schema, template helper or deployment. Experimental WebSocket
APIs still participate in export checks.

## Handling a failure

Reproduce the failure locally. Preserve the existing entry point where
possible and add a failing caller or wire example to the tests. Document
any necessary migration before changing the supported baseline. Keep old
release tags immutable. The [release workflow](automation.md) requires these
checks before automatic tagging.

For local package, recovery and saturation tests, follow the
[release validation checklist](validation.md).
