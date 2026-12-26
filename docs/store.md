# Storefront and order requests

Start the website with `go run ./cmd/site` and open
[Store](http://127.0.0.1:8080/store). The built-in catalog lists
Studio Desktop (Developer edition) and links to [DMK Press](https://www.dmkpress.com/catalog/computer/programming/978-5-93700-544-1/)
for print and PDF orders. The framework
remains free. The [Studio waitlist](studio-waitlist.md) has its own
configuration. The publisher handles book pricing, availability and checkout.

## Optional file exchange

Set `SITE_STORE_DIR` to an absolute private directory (0700) outside
the checkout and the web root, owned by the single site process. Without
it, the site never accepts requests. Use a separate test directory and
synthetic addresses for local checks.

    export SITE_STORE_DIR="$(mktemp -d)"
    go run ./cmd/site

Install the version 1 public catalog as catalog.json using an atomic
rename. The site reads it on each Store request, with a 1 MiB limit
and up to 200 unique products. If the file is absent the built-in
preview is shown. A malformed catalog stops order intake. Check the
configuration with `go run ./cmd/site -check`.

A listing contains a stable SKU, Kind (book or software), Title,
Description and State. The soon and waitlist states are previews.
Only studio-developer supports the waitlist. External listings use a
full HTTPS Link. The go-dmk book is reserved for its publisher.
For available products the publisher of the catalog supplies a new
opaque Offer for each revision, integer KZT and USD prices in hundredths
and an inclusive Through build date for Studio. Zero disables a currency.
No drafts, order records or private credentials belong in the catalog.

## Request handling

An available listing lets a visitor send an email address, a currency
choice and consent to contact. One request covers one item. The server
checks the current offer and derives the amount. It accepts only a
same-origin form submission. In production use https://shanraq.com
behind a trusted loopback proxy that sets the last X-Forwarded-For
entry to the connecting client. Limit request rates at the edge.

The site atomically replaces inbox.json (0600). Only the site may write
it. Copy this file over a private channel for regular operator import.
Never expose it as a static file, commit it, log form bodies or share
it with an analytics service. Each form has an idempotency ID. A repeated
submission with that ID creates at most one entry in the retained inbox.
New writes drop entries older than 30 days. Import frequently, monitor
the 5,000-entry limit and remove residual personal data on inactive
installations according to your retention policy.

An order request does not verify the buyer's email, charge a card, send
email, grant a license or deliver a book. Confirm intent and payment
independently before fulfilling any order.

## Checkout and payment verification

1. **Review.** POST /store checks the catalog and produces a signed review
   valid for 15 minutes. The review binds the price, currency, product,
   update entitlement and email to the order. Keep a single site process.
   A restart invalidates outstanding reviews.
2. **Confirm.** POST /store/confirm checks the current offer again. A valid
   confirmation records a pending request and displays a reference starting
   with SR-. Repeating the same confirmation does not create another order.
3. **Pay.** By default the operator arranges payment by email. For KZT only,
   a production site with SITE_STORE_DIR can also set SITE_KASPI_URL to a
   verified merchant link of the form `https://pay.kaspi.kz/pay/<id>`.
   Verify the link and permitted goods with Kaspi before enabling it.
   Leave it unset for a preview. The buyer must enter the exact total and
   include the order reference in the payment message.
4. **Reconcile.** Check the paid transaction in the merchant account.
   Match the order code, amount, currency and unique transaction reference
   before recording a payment or delivering an item. Investigate missing
   or mismatched details. A redirect, message or screenshot cannot settle
   an order. The site does not implement a bank callback.

## Local checkout demonstration

Run `SITE_CHECKOUT_SANDBOX=1 HTTP_ADDR=127.0.0.1:8080 go run ./cmd/site`
and open [the test checkout](http://127.0.0.1:8080/store/sandbox).
Switch between KZT and USD and try approval, decline and cancellation.
Only synthetic orders are available here. The demo does not write to the
inbox, contact a provider, or issue licenses. Production rejects this flag.
