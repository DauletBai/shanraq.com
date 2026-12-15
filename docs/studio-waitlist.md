# Studio launch waitlist

The site serves /studio/waitlist. By default registration is disabled and no
personal information is stored. To test locally, create a private directory
outside the checkout and use synthetic addresses.

```sh
export STUDIO_WAITLIST_DIR="$(mktemp -d)"
go run ./cmd/site
```

For a single Linux site process behind a trusted loopback reverse proxy, set
these systemd service options. Use the canonical HTTPS origin shanraq.com.
The proxy must set the last X-Forwarded-For entry to the direct client address.

```ini
[Service]
StateDirectory=shanraq-interest
StateDirectoryMode=0700
Environment=STUDIO_WAITLIST_DIR=/var/lib/shanraq-interest
```

The service atomically replaces registrations.json, mode 0600, after a
change. Keep this directory outside static paths, source control, build
artifacts and long-lived backups. Do not share it across writers. Review
counts locally as the operator without printing addresses.

```sh
cd /var/lib/shanraq-interest
python3 - <<'PY'
import collections, json
with open("registrations.json") as f:
    entries = json.load(f)
print(len(entries))
for key in ("Platform", "Use"):
    print(key, collections.Counter(row[key] or "unspecified" for row in entries))
PY
```

The file appears after the first registration. The cap is 5,000 entries.
Duplicate addresses retain the original preferences and withdrawal receipt.
The browser that joined can withdraw using its private cookie. Registration
records expire after 90 days, with cleanup at startup and hourly. If the site
is retired, erase the remaining records. Submissions record consent to one
launch email. The form neither verifies mailbox ownership nor sends messages.
Treat counts as expressions of interest and review addresses before any
separately authorized delivery. No public list or export endpoint exists.
