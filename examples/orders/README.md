# Order desk

Build a JetHTTP order management panel with a PostgreSQL model, sign-in,
roles, editable records and reports. The sample uses fictional orders in
one currency. No payment processor or customer data is required.

## Start a disposable order desk

From the RC7 checkout on macOS or Linux, put Go 1.27.5 or later,
Make, Bash, OpenSSL 3 and the PostgreSQL tools (`initdb`, `pg_ctl`, `psql`)
on your PATH. Run as a regular user. The first build may download pgx.

```sh
bash examples/orders/demo.sh
```

This starts a local PostgreSQL cluster on a private Unix socket, the worker
and a panel at [localhost](https://localhost:18444/). Leave the terminal open.
It prints the SHA-256 fingerprint of the temporary self-signed certificate.
Verify that fingerprint in your browser before entering credentials. No system
trust settings change. For an existing trusted certificate, use the manual
setup below.

1. Open separate browser profiles for `seller`, `manager` and `director`. All three are demo
   owners. Read the passwords from the private files listed in the terminal.
2. On the first sign-in leave the authenticator code blank. Confirm each password,
   enter the setup key in an authenticator, verify the code, save the recovery
   code privately and sign in again with the next code.
3. Open **Customers**. Steppe Books and Alatau Tea are already present. From
   **Records**, expand **Import and export** and load [drafts.json](drafts.json)
   from this checkout. Follow the [approval exercise](#approval-exercise).
4. Stop with Ctrl+C. This removes the demo cluster, generated files, passwords
   and TLS keys. Use fictional data only. Remove the test entries from the
   authenticator when finished.

## Generate the application

Run these commands from this framework checkout with Go, Make and Bash.
Choose a new destination. The generated module references your checkout
locally and uses pgx. Keep the checkout in place while running the example.

```sh
make build
bash examples/orders/generate.sh ../orderdesk
cd ../orderdesk
```

The script builds the panel and writes a migration for review. It leaves
the database untouched. Read `review.sql` and follow the
[PostgreSQL panel instructions](../../docs/application.md#run-a-postgresql-panel)
starting at the SQL review step. Use a fresh, disposable database and
your own local HTTPS certificate. Run `./panel` after owner setup.

## Try order approvals

For this variant, start from the framework root with a separate directory
and an empty database. The report exercise below uses different data.

```sh
make build
bash examples/orders/generate.sh ../approvals --workflow
cd ../approvals
```

Review and apply `review.sql`. This variant also registers a background
task. Before bootstrapping the owners, review and apply the
[runtime migration](../../postgres/migrations/000000_runtime.up.sql)
once in the same database. Continue with the
[panel setup](../../docs/application.md#run-a-postgresql-panel).
Create owners named `seller`, `manager` and `director` with separate passwords and authenticators. Use separate browser
profiles so that each person keeps a separate session.

Apply `psql -X -v ON_ERROR_STOP=1 -f customers.sql` once to this empty
example database. Import `drafts.json` in **Records**. The file expects customer
IDs 1 and 2. For a real directory, create customers in the panel and use
their actual IDs. Start only the generated `panel` and its worker. The
development API has its own policies and can bypass the approval workflow.

### Approval exercise

1. In **Customers**, choose **Show orders** for Steppe Books. Both sample orders
   start in `pending`. Edit the weight on SO-2001, save, reopen it and use
   **Previous values** and **Restore** to recover the original 1.25 kg.
2. Request approval to move SO-2001 to `paid`. The order stays pending and
   locked. Check that you cannot approve your own request.
3. As `manager`, open **Approvals**, refresh and review the submitted
   values. Approve the request. In the first session, refresh and reopen
   SO-2001. You can now move it directly to `shipped`. In **Approvals**, mark
   the decision as read. It stays in recent history.
4. Clear the customer filter. Request cancellation of SO-2002. Have the second owner reject it.
   The order should remain pending and editable.
5. As `seller`, request payment approval for SO-2002 ($125). Open
   **Approvals → Approval rules**. The first review goes to `manager` for
   30 minutes. After approval, refresh as `director`. The second review
   has its own 60-minute deadline. The order only becomes paid after both
   decisions. After a deadline, another eligible owner can step in.

These actions only update records. No payment is taken and no parcel is
dispatched. See [workflow rules and storage](../../docs/application.md#order-approvals)
before enabling this in another panel.

### What to verify

- The customer list shows linked record counts. **Show orders** filters
  records and preselects the customer for a new order. Owners can add or
  rename customers. A stale edit requires a refresh.
- Each order reference starts with an uppercase ASCII letter or digit and
  uses up to 40 uppercase letters, digits or hyphens. Use a fresh reference
  for each operation. The panel locks it after creation. A repeated creation
  returns HTTP 409. Check the existing order before retrying a lost response.
- Repeat the same import. A duplicate rolls back the entire batch, with the
  failing row reported. Amounts must be positive integer US cents and the
  optional weight must be positive. A status records an internal decision.
- Deploy each company in a [separate workspace](../../docs/application.md#separate-company-workspaces)
  with a dedicated database and key. Reuse of a reference across companies
  is intentional. Keep one worker per workspace.
- For a recovery check from the repository root, run `make build` and
  `SHANRAQ_TEST_BATCHES=1 bash scripts/test-postgres.sh`. The test starts
  its own cluster, exercises conflicting writes, reclaims an expired job,
  stops the disposable cluster immediately and checks both databases after
  restart. Backups and off-site recovery need separate operational testing.

## Check the results

Use the basic application generated without `--workflow` for this exercise.

1. Sign in as the owner, complete authenticator enrollment and sign in again.
   In **Records**, expand **Import and export** and import `orders.json` once.
   There should be ten rows on the first page and two on the next.
2. Open **Reports**, select **Status** and sum **Usd cents**. Choose
   **Run report**. These totals include every status, including cancelled
   orders. They measure order amounts, not revenue.
3. In **Records**, apply an exact filter on **Status** equal to `paid`.
   Open **Reports** again. Only six orders should remain, totaling USD 117.00.
4. Clear the filter. Group by **Placed at** and sum **Weight kg**.
   The report covers three UTC months. Nine orders have a weight,
   totaling 62.25 kg. The three missing weights remain unknown.
5. Change a status and run the report again. Use **Activity** to find the
   edit. To try read-only access, create a Viewer in **Team** and enroll
   that account separately.

| Status | Orders | USD cents |
| --- | ---: | ---: |
| paid | 6 | 11,700 |
| cancelled | 2 | 3,100 |
| pending | 2 | 5,200 |
| shipped | 2 | 5,000 |
| All | 12 | 25,000 |

The model constrains the allowed status names. Workflow transitions,
unique order references and payment reconciliation are application rules
to add before using real orders. Reimporting the file creates duplicates.


## Count pending orders in the background

With the workflow variant above, run `./panel -worker` in a second terminal
with the same workspace configuration. The worker logs the pending order
count for the current UTC hour and then once an hour. It never charges a
customer or modifies an order.

Open **Jobs** as an owner. Select **Pending orders**, leave the delay at
zero and choose **Queue job**. Refresh the list and match its job ID to
the count in the worker log. Try a delayed run with the worker stopped,
then start it again. The one-time job stays queued across restarts.
See [task setup and retry rules](../../docs/application.md#background-jobs).


## Outbound webhooks

The disposable demo always simulates delivery locally. In a separate manual
installation the worker logs simulated delivery when both settings are absent.
For real delivery configure the worker **before processing orders**.

- Set `ORDER_WEBHOOK_URL` to a fixed operator-controlled HTTPS endpoint with
  no credentials, query or fragment. Restrict worker egress to that service.
  Install curl on the worker. Redirects are disabled and the timeout is five seconds.
- Set `ORDER_WEBHOOK_KEY_FILE` to a private file containing at least 32 random
  bytes. Each workspace needs its own key. The sender uses all bytes verbatim.
  Share the key with the receiver through a separate secure channel.
- Expect a JSON POST with `model`, `event`, `record`, `from` and `to` as strings.
  Verify `X-Shanraq-Signature` as hex HMAC-SHA256 over the ASCII Unix seconds
  in `X-Shanraq-Timestamp`, a period and the raw body. Use a constant-time
  comparison, reject stale timestamps and deduplicate `Idempotency-Key`
  (`orders-<event>`) per workspace. Persist the receipt before returning 2xx.
- Jobs can arrive more than once or out of order. The default budget is five
  attempts. Check **Jobs** for failures. Switching from simulation to real
  delivery does not replay completed jobs.
