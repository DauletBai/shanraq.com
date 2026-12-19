# Tea House

Run `bash demo.sh` with Go 1.27.5+ and PostgreSQL tools installed. Visit
[the store](http://127.0.0.1:8091/), register a test account or use the random
manager password printed at startup. Ctrl+C deletes the temporary database.
Run `bash demo.sh test` for the integration tests in another disposable database.

For persistent data, set `SHOP_DATABASE_URL` to a dedicated empty database,
run `go run . -create-admin manager` once in a private terminal and start
the app with `go run .`. Startup applies the migrations. The store uses
simulated payment and delivery. Keep it local and use only fictional data.

Open My orders to check itemized receipts and add a purchase to your cart
again at current prices. You can cancel before processing starts.

Managers can open Inventory to set counts and low-stock thresholds by variant.
Complete orders under All orders and check Sales for revenue and best sellers.
Sales uses the date each completed order was placed (UTC) and its USD receipt.

Managers can create, pause or resume codes under Promotions. Set a percentage,
minimum subtotal and final UTC day. Sign in before checkout to earn one point
per full USD on completion. Each point saves $0.01. Completed spending of
$100 or $250 unlocks 5% or 10% off. The better of the code and member rates
applies. My orders shows the balance. Cancellation restores spent points.

Open Products to add categories, variants, photos and discounts. Open
Storefront to set the name, headline, introduction, accent and display currency.
Display conversions use fixed example rates. Orders are recorded in USD. Edit the HTML, CSS and browser
behavior in `public/`. Rebuild after changes to embedded files. A local
framework link in go.mod requires the source checkout to stay available.

[Full walkthrough and setup](https://github.com/DauletBai/shanraq.com/tree/main/examples/shop)
