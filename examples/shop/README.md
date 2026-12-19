# Tea House · Shanraq Go

[Try the storefront](https://shanraq.com/examples/shop) or generate an editable
Go application. The browser preview simulates orders in one tab. The full
starter runs against a dedicated PostgreSQL database. Both use fictional
delivery locations and a demo card. No payment or shipment takes place.

## Start locally

See the [README on pkg.go.dev](https://pkg.go.dev/shanraq.com#section-readme) for the versioned installation commands.

Build from the current checkout to get the rewards, inventory, sales and order features below. The RC3
CLI includes the earlier catalog and checkout. Use Go 1.27.5+, Bash and PostgreSQL tools on PATH (`initdb`,
`pg_ctl`, `psql`). Run as a regular user. The first build needs access to
the pinned pgx dependencies or a populated Go module cache.

From the framework root, run `make review-shop` for a disposable copy.
To keep the application files, generate your own project instead.

```sh
go build -o bin/shnrq ./cmd/shnrq
export PATH="$PWD/bin:$PATH"
shnrq new ../tea-house --template ecommerce
cd ../tea-house
bash demo.sh
```

The default module is `example.com/tea-house`. Pass a module after the
directory to override it. A local CLI links the new project to the source
checkout. Keep that directory in place. Outside the checkout, use
`shnrq new -local /path/to/shanraq.com shop --template ecommerce`.
The shop has its own routes and launcher. Use `go test ./...` and `bash demo.sh`
here. The default starter's resource and wiring commands target a different layout.

Open [Tea House](http://127.0.0.1:8091/). For a port conflict, set
`HTTP_ADDR=127.0.0.1:8095` before running the script. Each launch uses a
private Unix socket and a fresh local database. Ctrl+C removes that database.
Use synthetic accounts only. Do not reuse a real password.

## Walk through a sale

1. Filter by availability, sort by price or search for Jasmine. Open a product
   and return to the catalog. Add one Morning Assam and one Jasmine Mist.
   Reload the page. With browser storage available the cart still shows **$26.50**.
2. Sign in and choose **Create an account**. Use a test username and a demo
   password with at least 15 characters. A new account inherits the guest
   cart when it has no saved cart. Guest orders stay separate.
3. Choose **Place demo order**. Escape and **Back to cart** leave stock
   unchanged. Choose pickup or demo delivery and **Confirm demo order**.
   Check the receipt under **Account → My orders** and sign out.
4. Sign in as `manager` using the randomly generated password printed in
   your terminal. Open **Products** to create, edit, archive or restore a tea.
   Open **All orders** to process, complete or cancel an open order.
   Cancellation returns items to stock once. Completed orders are final.

The system theme is used until the visitor chooses a theme. The footer
follows the visitor's local year. To rebrand the store, put your images in
`public/` and change the favicon, header and tin sources in `public/index.html`.
Include the reduced-motion variants. Restart after changing embedded files.

## Track inventory and sales

In the browser preview, open **Demo manager** below the cart. Try changing
the count for Amber Rooibos 250 g, then place an order and choose **Sales →
Complete**. This ends the cancellation period. Only this tab's sample data
changes. The preview has no access to a manager account or a store database.

In the generated app, sign in as a manager. Open **All orders** to start
processing and complete orders. Only administrators can use the inventory
and sales endpoints.

- **Inventory** shows each active variant separately. Search by name or
  size and filter by stock level. Expand a row to set the absolute count
  and alert threshold. The default threshold is three. A positive count at
  or below the threshold is low, and zero is sold out. The last five quantity
  changes include checkout, cancellation and manual edits. If another action
  changed the count, reopen Inventory and check the latest value before saving.
- **Sales** covers the last 7, 30 or 90 UTC calendar days including today,
  grouped by the day the order was placed. Only completed orders contribute
  to revenue, average order value, units sold and the top five variants by
  units. Open and cancelled orders have separate counts. Prices come from
  receipts in USD after discounts. Changing the display currency, editing
  prices or archiving a product leaves historical totals intact.

## Promotions and customer loyalty

In the preview, apply `TEA10` to a $12 tin for a total of $10.80. Choose
**Demo manager → Sales → Complete**, then open **Orders**. Spend the 10
points on your next order for $0.10 off. The preview treats this tab as
one demo member. The sample code lasts through the UTC date shown under
**Promotions** and only exists in the preview.

In the generated store, sign in as manager and open **Promotions**. Create
a code with 3–24 letters, digits, underscores or hyphens. Choose 1–90% off,
a minimum subtotal in USD and an inclusive expiration date (UTC). Codes are
case insensitive and reusable. Pause or resume them as needed. Choose a
new code to change the terms. Guests may enter a code. Sign in before
ordering to earn or spend points.

- The subtotal already includes product discounts. The higher of the promo
  and member rates applies once. The discount rounds down to whole cents.
- Completed orders earn one point per full USD after all savings. At $100
  in completed purchases, members save 5% on subsequent purchases. At
  $250, they save 10%. **My orders** shows progress and available points.
- At checkout, opt in to spend available points at $0.01 each, leaving at
  least $0.01 due. Confirmation debits the balance. Cancellation returns
  those points once. Pending and cancelled orders earn nothing.
- The server checks the code and balance again at checkout. Receipts keep
  the original prices and savings. Sales reports allocate discounts and
  points across the order lines so their totals reconcile.

Migration `006_rewards.up.sql` credits existing signed-in customers for
their completed purchases once. Back up a persistent database before
upgrading. Generated projects are independent copies, so update the
application, migrations and browser files together.

## Review an order

Open **Orders** in the preview or **Account → My orders** in a signed-in
store. Receipts show the original variant, quantity, unit price, subtotal,
delivery method and date. Preview orders stay in this tab. Older text-only
preview receipts remain readable.

**Buy again** adds all the original variants to your existing cart at
current prices. If a variant is unavailable or a cart limit would be
exceeded, the cart stays unchanged. Review the cart and confirm separately.

**Cancel order** returns the items to stock once. A customer can cancel
their own order only while its status is **Placed**. Once processing starts,
only a manager can cancel it. The preview simulates cancellation in this tab.
There are no real charges or refunds.

## Customize the store

Each sample tea has a 100 g and a 250 g tin. Selecting a size changes the price,
stock and product link. Products with one available variant show a plain label.

In **Account → Products**, enter a category or choose an existing one. Use
**Add variant** on a base product for another size. Each option has a unique
label within its family, separate stock, price, photo and archive status.
Archiving one option leaves the others visible. Upload JPEG or PNG images
up to 1 MiB and 1600 × 1600 pixels. The server re-encodes each as JPEG and
also limits the result to 1 MiB. Remove a photo to restore the illustration.

Set a whole-number discount from 0 to 90%. PostgreSQL rounds each discounted
unit to the nearest US cent, with a minimum of one cent. The order saves the
unit price and variant label at checkout. For example, Morning Assam 100 g
and 250 g together cost $36.30 after the larger tin's 10% discount.

In **Account → Storefront**, edit the store name, headline, introduction,
accent and default currency. A visitor's currency choice lasts for the tab.
Display rates are fixed examples (1 USD = 0.90 EUR, 0.78 GBP or 500 KZT).
Converted unit prices are rounded before multiplication. Orders and receipts
remain in USD. The browser preview has no administrator or upload endpoint.

## Keep data between restarts

In a generated project, set `SHOP_DATABASE_URL` to a **dedicated** PostgreSQL
database with schema creation privileges. Start with an empty database.
Startup applies the embedded migrations in order and checks their digests.
Add new migration files instead of changing applied files.

```sh
go run . -init
go run . -create-admin manager
go run .
```

Run the second command once in a private terminal. It creates a fresh admin
and prints a random password. It refuses to elevate an existing account.
Sign in over HTTPS or a browser that supports secure cookies on loopback.
The server binds to `127.0.0.1:8091` by default. Keep this learning example
local. It does not include real billing, address collection or production
operations. Carts and pending retries are kept in the same browser. Avoid
concurrent checkout in multiple tabs and clear site data on shared devices.

## Docker Compose from the framework checkout

Use Docker Engine and Compose v2+ from the framework root.

```sh
export SHOP_PASSWORD="$(openssl rand -hex 24)"
docker compose -f examples/shop/compose.yaml up --build -d --wait
curl -fsS http://127.0.0.1:8091/healthz
docker compose -f examples/shop/compose.yaml exec shop /shop -create-admin manager
```

Keep the same database password for later runs. Stop with
`docker compose -f examples/shop/compose.yaml down`. Add `--volumes`
only when you intend to erase the demo database.

## Tests and implementation

Run `make test-shop` from the framework root or `bash demo.sh test` in a
generated app. The test uses an empty disposable database. Never point
`SHOP_TEST_DSN` at an existing store. The suite checks concurrent retries,
stock contention, rollback, access control, price changes, cancellation, inventory history,
sales totals and restart. `make test-shop-docker` checks the Compose deployment separately.

For a browser check, start the documentation site with `go run ./cmd/site`.
With Playwright and Chromium available, run `node scripts/test-shop-ui.cjs`.
Set `CHROME_PATH` to use an existing Chrome binary. The check uses isolated
browser contexts and keeps demo purchases in memory.

- [Checkout](_app/main.go) uses strict input decoding, integer USD cents,
  ordered row locks and a request UUID for idempotent retries.
- [Store routes](_app/store.go) check the authenticated identity and role.
  Product versions protect against concurrent stock updates. Order lines
  preserve purchased names and prices.
- [Browser code](public/shop.js) and [account views](public/account.js) use
  the same origin. Signed-in orders are scoped to the current user.
- [Tests](_app/main_test.go) exercise the generated handlers. The CLI copies
  the Go files from `_app/` into the application root.
