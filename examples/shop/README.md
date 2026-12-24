# Tea House storefront and owner dashboard

The documentation demo at `/examples/shop` uses a fictional customer. Try Account → Orders, Favorites, Reviews and Addresses without signing in. The data lives in session storage in that tab. Open **Demo manager** below the cart to try branding, checkout settings, the owner guide, policy drafts, fulfillment, inventory, promotions and sales. Use **Catalog** to organize the six demo variants, edit attributes, add photos and preview search metadata. The demo is excluded from indexing. Use the standalone shop to manage products and variants. No customer API or account credentials are exposed by the documentation server.

On screens at least 900 px wide the owner dialog takes 90% of the viewport in both directions. The navigation and workspace scroll independently. On phones the dialog keeps its single-column flow.

The standalone shop serves product metadata, canonical links and Product/Offer JSON-LD in the initial HTML. Catalog updates use the product version, including stock changes. URLs retain the numeric ID across renames. Archived products and children of archived parents are unavailable. This local example uses its HTTPS loopback hosts. Configure a trusted public origin and the listener host allowlist before adapting it for public use.

## Run the local JetHTTP shop

Use the source checkout, Go 1.27.5, PostgreSQL 14+ and a local HTTPS certificate valid for 127.0.0.1. The server is a separate module so the PostgreSQL driver stays out of the framework dependencies. Use an empty, dedicated database with a role that can create its schema. The example enables registration and creates tables on first start. Never point it at an existing application's database.

For a local PostgreSQL installation with a working Unix socket and a local development certificate, run these commands from the repository root. Adjust the connection string and file paths for your machine.

```sh
createdb tea_house
cd examples/shop/server
export SHOP_DATABASE_URL='host=/tmp dbname=tea_house sslmode=disable'
export SHOP_CERT=/absolute/path/to/localhost.pem
export SHOP_KEY=/absolute/path/to/localhost-key.pem
go run .
```

Open https://127.0.0.1:18443/ and use **Sign in → Create an account**. Use only fictional data, a unique demo password and a local test certificate. Store private keys outside the source tree. Use a dedicated browser profile for local tests. Browser cookies are shared across ports on the same hostname.

- Browse as a guest. Sign in to save favorites, write a private review, manage up to ten addresses and place a demo order. Guest carts stay in this browser. Signing in transfers the guest cart only if the account cart is empty. Otherwise the two remain separate.
- To try recovery, leave checkout before confirming and sign in from another browser. The shop restores product IDs and quantities and checks the current catalog. No stock is reserved. Use **Clear cart** to discard it. If a device has changed the cart, reload to review the saved version. A confirmed purchase consumes the matching cart in the order transaction. An unconfirmed request can be retried in its original tab with the same request ID.
- Each tea has one favorite and one review per account across tin sizes. Use **Save for later** to move a line to Favorites. In **Account → Favorites**, choose a size to add one tin or remove the favorite.
- Choose **Store pickup** or add a fictional address in **Account → Addresses** before selecting **Delivery**. Changing or deleting a saved address leaves old receipts intact.
- Try **TEA10** at checkout. The server checks stock, prices and discounts. It saves the receipt and deducts stock in one transaction. Retrying the same request ID never deducts stock twice. Use **My orders** to reorder or cancel a placed order.
- Sign out and sign in from a different browser to see the same account data. No charges or shipments take place. Completed orders earn one point per whole USD paid for merchandise. A cancellation restores reserved stock and redeemed points.

## Open the owner dashboard

Register a separate account for the owner. Verify that you control it before granting access. In another terminal, use the same shop database and the same server directory. Replace `shopowner` with your registered username.

```sh
cd examples/shop/server
export SHOP_DATABASE_URL='host=/tmp dbname=tea_house sslmode=disable'
go run . grant-admin shopowner
```

Sign in again and open **Account → Store management**. The operator can remove access with `go run . revoke-admin shopowner`. Both commands invalidate existing sessions for that account. The browser cannot grant roles. Admins share changes through PostgreSQL and can see delivery details for all orders. Use test data only.

| Section | What to do |
| --- | --- |
| Storefront | Set a name, headline, introduction, accent and default display currency. Upload a logo and browser icon. Check both previews, save and reload the storefront. |
| Products | Create or edit a product, add a size or archive a listing. Set a price in USD, a discount, a stock count and an optional photo. |
| Catalog | Assign a category and optional subcategory to each size. Edit up to eight attributes, three extra photos, a readable URL, a title and a description. |
| Inventory | Review recent stock movements and set a low-stock threshold per variant. If a checkout changes the count, reopen the section before saving again. |
| Checkout | Enable pickup and set the public pickup address, configure flat-rate delivery, free shipping and transit time, then choose demo card or payment on receipt. |
| All orders | Start processing, then complete after simulated pickup or dispatch. A shopper can cancel a placed order. An admin can also cancel during processing. |
| Payments | Review captured, refunded, net and due amounts, expand the event history and simulate a full refund. |
| Promotions and Sales | Set an expiry in UTC, pause a code and check completed sales for the selected period. Prices and sales use USD. Other currencies use sample rates. |
| Customers | Search by username, filter by purchase count or personal discount, open individual receipts and set a personal rate. |
| Documents | Read the [owner guide](public/owner.txt) and prepare the [privacy policy](public/privacy.txt) and [terms of use and sale](public/terms.txt). |

### Customer management

**Customers** counts active accounts in the dedicated shop database. Buyers have completed at least one order. Repeat rate is the share of those buyers with two or more completed orders over their lifetime. Search and segment filters affect only the list. Merchandise spending in USD excludes shipping, cancelled and open orders. The demo uses a single fictional account in this tab.

Admin requests to `GET /api/admin/customers` accept a literal username substring (`q`), a segment (`new`, `once`, `repeat` or `personal`) and the last username (`after`) for the next 20 rows when `more` is true. Use `GET /api/admin/orders?customer=alice` with optional `before` order ID for receipts. To edit a rate, send `{"username":"alice","personal":15,"version":0}` to `POST /api/admin/customers` with the version from the directory. A stale version returns 409. Set 0 to clear the rate.

Checkout applies the highest of the personal rate (0–50 whole percent), loyalty tier and valid promotion to the product subtotal after item discounts. Points apply afterwards. Rate changes and checkout lock the same account. Refresh a stale quote before ordering. A retry with the same order request keeps the original receipt.

### Test a checkout

Open **Checkout** and save the delivery and payment settings. The defaults offer free pickup, delivery in three days for $4.50 and free shipping from $35.00. The threshold uses the merchandise subtotal after discounts, before points. Points apply to merchandise only. Sales include delivery, which is also reported separately. Best sellers and loyalty totals exclude shipping.

Choose **Demo card · Declined** to try a failure without losing stock or points. An approved card shows a simulated refund on cancellation. **Pay on receipt** stays due until completion and becomes void on cancellation. Older receipts without payment details remain readable. No card numbers are collected.

The standalone server reads rates from `GET /api/checkout` and accepts versioned updates from administrators at `POST /api/admin/checkout`. Submit `checkout_version`, `payment` (`card`, `decline` or `on_receipt`) and the expected total in USD cents with the order. The server recalculates the total and rejects stale settings. Retry an uncertain result with the same request ID and body to retrieve the original receipt even after rates change.

The local shipping and payment policies in `server/checkout.go` run inside the inventory transaction. Keep them free of network calls. Live integrations would need durable payment and shipment records, idempotent provider requests, verified callbacks, reconciliation and refund handling outside that transaction.

### Simulated gateway and reconciliation

Open **Payments** as an admin or in Demo manager. Totals include shipping and cover all recorded USD payments. Captured includes open card orders. Sales includes only completed orders. Orders without payment metadata are excluded from Payments. The migration imports previous payment receipts without guessing missing operators or times. Preview data stays in the browser tab.

* `GET /api/admin/payments` returns totals and the newest 20 orders with events. When `more` is true, pass the last ID as `?before=42` for older orders. Totals do not change with pagination.
* `POST /api/admin/refunds` accepts e.g. `{"id":42,"expected_total_cents":1200,"reason":"returned"}`. Choose `returned`, `duplicate` or `service`. Only a completed, captured payment can be reversed. The server checks the supplied total against the capture and receipt. Retry the identical request after a lost response. A conflicting reason or stale amount returns 409.
* The local simulator records events in the same transaction as order state. Cancelling reverses a card capture or voids an unpaid balance and restores inventory. A full refund after completion reverses sales, spending and loyalty credits including any points redeemed. Reconcile stock separately. No bank is connected and no funds move.

### Image checklist

Choose PNG or JPEG files up to 1 MiB each and no larger than 1600 × 1600 px. Try a transparent 512 × 512 px logo, a simple 128 × 128 px icon and a 1000 × 1000 px product photo. The browser fits branding into 192 × 192 and 64 × 64 px squares and sends PNGs to the server. Reset restores the default mark after saving.

### Publish reviewed documents

In **Documents**, choose a policy and click **Load sample**. Replace the bracketed fields and remove the brackets. Use up to 20,000 characters of plain text. Preview and save the draft. **Publish** makes the saved version visible in the footer. Further edits remain private until published. **Unpublish** withdraws the public copy and retains the draft. After a version conflict, copy your changes before reopening the section.

These are editable examples. Verify the seller, territories, languages, actual data flows, lawful grounds, retention, delivery, payment, cancellation and return policies with local counsel before launch. For Kazakhstan, consult the official texts on [personal data](https://old.adilet.zan.kz/rus/docs/Z1300000094), [consumer protection](https://old.adilet.zan.kz/rus/docs/Z100000274_) and [domestic trade](https://old.adilet.zan.kz/rus/docs/V1500011148). The shop does not provide live payments, shipping or a record of each customer's acceptance of a policy.

## Tests

Run from `examples/shop/server`. Without a test DSN the rate and anonymous access checks run. The integration test creates accounts and orders and exercises concurrent retries, role changes, fulfillment, points, stock conflicts and private drafts in a disposable database. Use a separate name ending in `_test`.

```sh
createdb tea_house_test
SHOP_TEST_DATABASE_URL='host=/tmp dbname=tea_house_test sslmode=disable' go test -race -count=1 ./...
go vet ./...
```
