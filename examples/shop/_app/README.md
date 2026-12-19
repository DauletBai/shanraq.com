# Tea House

Run `bash demo.sh` with Go 1.27.5+ and PostgreSQL tools installed. Visit
[the store](http://127.0.0.1:8091/), register a test account or use the random
manager password printed at startup. Ctrl+C deletes the temporary database.
Run `bash demo.sh test` for the integration tests in another disposable database.

For persistent data, set `SHOP_DATABASE_URL` to a dedicated empty database,
run `go run . -create-admin manager` once in a private terminal and start
the app with `go run .`. Startup applies the migrations. The store uses
simulated payment and delivery. Keep it local and use only fictional data.

Edit the catalog in the manager account. Edit the HTML, CSS and browser
behavior in `public/`. Rebuild after changes to embedded files. A local
framework link in go.mod requires the source checkout to stay available.

[Full walkthrough and setup](https://github.com/DauletBai/shanraq.com/tree/main/examples/shop)
