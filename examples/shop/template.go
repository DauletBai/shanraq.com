// Package shop embeds the editable e-commerce starter for shnrq.
//
// Run shnrq new tea-house --template ecommerce and then bash demo.sh in
// the generated directory. The manager can organize products by category,
// upload photos, add options with separate inventory, set discounts and
// customize the storefront. Inventory tracks counts and low-stock thresholds.
// Sales reports summarize completed orders by placement date in UTC.
// Managers can schedule expiration dates and pause promo codes. Members
// earn points on completed orders and unlock discounts as spending grows.
// Customers can review receipts, reorder at current prices and cancel
// before processing. Payment and delivery are simulated.
//
// See the [setup guide] for a persistent database and Docker Compose.
//
// [setup guide]: https://github.com/DauletBai/shanraq.com/tree/main/examples/shop
package shop

import "embed"

// Files keeps the demo and generated projects on the same source.
//
//go:embed _app/*.go public migrations go.mod.tmpl go.sum.tmpl demo.sh _app/README.md
var Files embed.FS
