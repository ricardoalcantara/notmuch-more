# notmuch-more

A small, fast, read-only web UI for a [notmuch](https://notmuchmail.org) mail
index. Search with full notmuch syntax, read threads, open or download
attachments, and view the raw source, from any browser on your network. It
never changes mail, tags or the index, so it can sit next to whatever already
syncs your mail.

- **HTML mail is sandboxed.** Each HTML body loads in an `<iframe sandbox>`
  with a strict CSP: no scripts, and no remote images or tracking pixels until
  you click "Show remote images" for that message.
- **Fast on big archives.** Results are paged with a keyset cursor, so page 500
  costs the same as page 1.
- **One static Go binary** (stdlib + `golang.org/x/net/html`) in a small
  image with notmuch 0.39. Server-rendered pages, one small JS file, dark mode
  by default.

![notmuch-more on a desktop: folders and tags, the thread list, and an HTML newsletter in the sandboxed reader](assets/screenshot-desktop.png)

<p align="center">
  <img src="assets/screenshot-phone-list.png" width="260" alt="Thread list on a phone">
  &nbsp;
  <img src="assets/screenshot-phone.png" width="260" alt="Reading an HTML mail on a phone">
</p>

<sub>Screenshots use the test mail from <code>make fixtures</code>.</sub>

## Quick start

You need a Maildir that notmuch has already indexed, with the index in
`<Maildir>/.notmuch` (the default). Run the image as the user that owns the
mail files, with the Maildir mounted read-only:

```sh
docker run -d --name notmuch-more --restart unless-stopped \
  --read-only --tmpfs /tmp --cap-drop ALL --security-opt no-new-privileges \
  -u "$(id -u):$(id -g)" \
  -e MAILVIEW_ORIGIN=http://127.0.0.1:8080 \
  -p 127.0.0.1:8080:8080 \
  -v "$HOME/Mail:/mail:ro" \
  ghcr.io/ricardoalcantara/notmuch-more:latest
```

Then open http://127.0.0.1:8080. To reach it from other machines, bind the
port to a LAN address (e.g. `-p 192.168.1.10:8080:8080`), set
`MAILVIEW_ORIGIN` to that URL, and consider basic auth (below). Don't expose it
to the internet. For Docker Compose, see `compose.snippet.yml`.

**Index in another place?** If your notmuch database lives outside the Maildir
(e.g. `~/.local/share/notmuch/default`), mount it too and point the app at a
notmuch config of your own: `-v ~/.local/share/notmuch/default:/db:ro`, plus a
config file with `[database] path=/db` and `mail_root=/mail`, mounted in and
selected with `-e NOTMUCH_CONFIG=/path/in/container`.

**Several accounts?** If you tag mail by account (for example `work`,
`personal`), set `MAILVIEW_ACCOUNT_TAGS=work,personal`. Those tags then get
their own sidebar section and coloured pills in the list.

**Index updates.** Keep running `notmuch new` from your usual sync job. If the
index is being written while you search, the app retries once and then asks you
to try again in a moment.

## Build

```sh
make css build     # downloads pinned Tailwind into bin/, builds ./notmuch-more
make dev           # build and run with the settings in .env
make test          # unit tests (no notmuch needed)
make image         # docker build -t notmuch-more:dev .
```

The Docker build runs the tests, then builds a static binary. The runtime
image is `debian:trixie-slim` with notmuch 0.39.

## Configuration (environment)

Settings are environment variables. For local runs, copy `.env.example` to
`.env` (git-ignored) and use `make dev`, which loads it. Docker Compose can
read the same file with `env_file:`.

| Variable            | Default    | Meaning |
|---------------------|------------|---------|
| `MAILVIEW_ADDR`     | `:8080`    | listen address |
| `MAILVIEW_MAILROOT` | `/mail`    | Maildir root, used to list folders in the sidebar |
| `MAILVIEW_NOTMUCH`  | `notmuch`  | notmuch binary, or a wrapper script |
| `MAILVIEW_ORIGIN`   | (from Host)| the app's URL, e.g. `http://192.168.1.10:8090`. Requests for any other Host get 400 (blocks DNS rebinding). Also used in the mail frame's CSP and `cid:` URLs. Recommended. |
| `MAILVIEW_HOSTS`    | unset      | without `MAILVIEW_ORIGIN`: extra host names to accept, comma-separated. IP literals and `localhost` are always accepted |
| `MAILVIEW_ACCOUNT_TAGS` | unset  | tags that mark the account a mail came from, comma-separated (e.g. `work,personal`): shown under Accounts and as coloured pills |
| `MAILVIEW_SYNC_DIR` | unset | a writable directory shared with the host; enables the **Sync** button (see [Sync button](#sync-button)) |
| `MAILVIEW_USER` / `MAILVIEW_PASSWORD` | unset | optional basic auth. Set both or neither (the app refuses to start with only one) |
| `TZ`                | UTC        | time zone for dates (tzdata is built in), e.g. `Europe/Lisbon` |

The image sets `NOTMUCH_CONFIG=/etc/notmuch-config`, with `database.path=/mail`
and no excluded tags. Override `NOTMUCH_CONFIG` to use your own config.

## Run locally

### Against the test fixtures

```sh
make runtime-image                    # image with notmuch, used to index
go run testdata/mk-fixtures.go dev/mail
scripts/dev-index.sh                  # notmuch new + tags, on dev/mail only
make image run                        # hardened container on http://127.0.0.1:8080
```

The fixtures include a newsletter, a hostile HTML mail, inline `cid:` images,
hostile attachment names, Unicode/ISO-8859-1, a 3-message thread and 120 bulk
messages for paging.

### Against a copy of your own Maildir

Copy the Maildir into `dev/mail`, then run `scripts/dev-index.sh` and
`make image run`. `dev/` is git- and docker-ignored.

### Against a remote index over SSH (development only)

`scripts/notmuch-ssh.sh` stands in for the notmuch binary and runs it on
another machine over SSH, optionally inside a container (`docker exec`). It
allows only `search`, `show` and `count`, single-quotes every argument for the
remote shell, and reuses one SSH connection.

Set it up in `.env` (the last block of `.env.example`) and run `make dev`, or
by hand:

```sh
export NOTMUCH_SSH_HOST=user@mailserver        # required
export NOTMUCH_SSH_CONTAINER=my-notmuch-container   # optional: docker exec into it

# folder names only (no mail) so the sidebar can list folders
mkdir -p dev/server-skel
ssh "$NOTMUCH_SSH_HOST" 'cd /path/to/Maildir && find . -mindepth 1 -maxdepth 6 -type d -name cur -not -path "./.notmuch*"' \
  | sed 's|/cur$||' | (cd dev/server-skel && xargs -d '\n' -I{} mkdir -p {}/cur)

make build
MAILVIEW_NOTMUCH=$PWD/scripts/notmuch-ssh.sh MAILVIEW_MAILROOT=$PWD/dev/server-skel \
  MAILVIEW_ADDR=127.0.0.1:8081 ./notmuch-more

# integration tests against that index
NOTMUCH_BIN=$PWD/scripts/notmuch-ssh.sh go test -tags integration ./internal/nm/
```

Each notmuch call then costs an SSH round trip (about 100 ms on a LAN), so
pages take 0.1–0.2 s. Where notmuch runs locally, they take tens of
milliseconds.

## Deploy

The image is built by GitHub Actions when a version tag is pushed, and
published as `ghcr.io/ricardoalcantara/notmuch-more` with tags `1.2.3`, `1.2`,
`latest` and a short SHA. Pushes to `main` build nothing. It is
`linux/amd64`. To release:

```sh
git tag v1.2.3 && git push origin v1.2.3
```

The app only reads the index: something else must keep the Maildir synced and
run `notmuch new` (for example an mbsync + notmuch container on a timer).
Mount the same Maildir **read-only** and run the image as the user that owns
the mail files. `compose.snippet.yml` is a hardened service block; set
`YOUR_LAN_IP`, the mail path and the uid, then:

```sh
docker compose up -d --no-deps web
```

To build from source instead, put this repo next to your compose file and
replace `image:` with `build: ./web`.

Bind the port to a LAN address only, and set `MAILVIEW_ORIGIN` to the URL you
open, so requests for any other Host are refused.

### Behind a reverse proxy

To serve it as `https://mail.example.org` through a proxy that terminates TLS
(Traefik, Caddy, nginx), point the proxy at the container's plain-HTTP port
and set `MAILVIEW_ORIGIN=https://mail.example.org`. The app then accepts only
that Host, and uses that origin for the mail frame's CSP and signed URLs.

### Optional auth

Put `MAILVIEW_USER=` and `MAILVIEW_PASSWORD=` in an env file next to the
compose file (mode 600), referenced by `env_file`. Keep it out of the build
context and out of git (`.dockerignore` and `.gitignore` already exclude
`.env`).

## Sync button

notmuch-more never changes your mail, and it can't start your sync job:
the container has no Docker socket and runs nothing but notmuch. Instead
the **Sync** button leaves a note for the host, which runs the sync it
already has.

1. You click **Sync**. The app writes `request` into `MAILVIEW_SYNC_DIR`
   (only from its own pages, and not again while one is still waiting).
2. A systemd path unit on the host sees the file and starts your mail-sync
   service: the same one your timer runs, so two syncs never overlap. A
   click during a sync is kept and runs right after it.
3. A drop-in on that service deletes `request` when the sync starts and
   writes `status` (`started=`, `finished=`, `result=`). It writes as the
   directory's owner, not root, because the container can write there.
4. The page checks `/sync/status` every 2 seconds and reloads once a sync
   that started after your click has finished. The button's tooltip shows
   the last sync ("Synced 4 min ago", "Last sync failed, 2 h ago").

Set it up on the host (adjust the paths and the service name):

```sh
mkdir -p /var/lib/notmuch-more/sync
chown 1000:1000 /var/lib/notmuch-more/sync     # the container's user writes the request
install -D -m 755 contrib/systemd/notmuch-more-sync-status /usr/local/libexec/notmuch-more-sync-status
mkdir -p /etc/systemd/system/mail-sync.service.d
cp contrib/systemd/notmuch-more-sync.conf /etc/systemd/system/mail-sync.service.d/
cp contrib/systemd/notmuch-more-sync.path /etc/systemd/system/
systemctl daemon-reload && systemctl enable --now notmuch-more-sync.path
```

and give the container that one directory, read-write (the mail stays
read-only):

```yaml
    environment:
      MAILVIEW_SYNC_DIR: /sync
    volumes:
      - ./mail:/mail:ro
      - /var/lib/notmuch-more/sync:/sync
```

Without systemd, anything that watches `request`, deletes it, syncs, and
writes `status` the same way works. Without `MAILVIEW_SYNC_DIR` there is
no button.

## Security model

- **Read-only.** `/mail` is mounted `:ro`. The container runs `read_only`, with
  `tmpfs /tmp`, `cap_drop: ALL`, `no-new-privileges` and uid 1000. The app only
  runs `notmuch search|show|count`. Your sync job (`notmuch new`) stays the only writer of the index.
- **Sync button.** The app's only write is one small file in
  `MAILVIEW_SYNC_DIR`, after a POST that must come from its own origin.
  The host decides what runs; the app never starts a process except
  notmuch.
- **Child environment.** notmuch runs with a minimal environment: only
  `NOTMUCH_*` variables are passed on, never credentials such as
  `MAILVIEW_PASSWORD`.
- **Queries.** Each query is a single argv element after `--`, limited to 1000
  bytes, with no newlines. Thread IDs, part numbers and message IDs
  (base64url in URLs) are validated. Every call has a 10 s timeout (120 s for
  downloads), and at most 4 run at once.
- **Index updates.** If notmuch reports "database modified" or a lock error,
  the app retries once. If that fails too, it shows "The index is being
  updated, try again in a moment." (HTTP 503).
- **Host check.** Only the configured origin's host (or, without one, IP
  literals, `localhost` and `MAILVIEW_HOSTS`) is served, so a malicious page
  can't use DNS rebinding to read mail when auth is off.
- **App pages.** CSP has `script-src 'self'` and no inline script,
  `frame-ancestors 'none'`, `Referrer-Policy: no-referrer` and `nosniff`.
- **HTML mail.** The original HTML part loads from `/f/html/…` into
  `<iframe sandbox="allow-popups allow-popups-to-escape-sandbox">`, which allows
  no scripts and no same-origin access.
  - Its CSP is `default-src 'none'; style-src 'unsafe-inline'; img-src <origin> data:; font-src data:; form-action 'none'`
    plus a `sandbox` directive.
  - Remote images, tracking pixels, remote CSS and fonts are blocked. "Show
    remote images" adds `https:` to `img-src` for that one message only.
  - `cid:` references are rewritten to absolute, HMAC-signed URLs on the app
    origin, signed with a per-process key and valid for 12 h. The signature is
    needed because the opaque-origin frame may not send basic-auth credentials.
  - `<base target=_blank>` is injected so links open in a new tab.
    `<meta refresh>` and prefetch/preconnect links are removed.
- **Attachments.** Clicking an attachment opens it in a new tab
  (`/view/…`) only when the browser can show it safely: PDF, PNG, JPEG, GIF and
  WebP whose bytes match the declared type, audio/video whose bytes sniff as
  media, and any `text/*` except HTML, which is always served as `text/plain`.
  Everything else (HTML, SVG, XML, archives, mismatched bytes) is downloaded.
  Inline responses still carry `CSP: default-src 'none'; sandbox` and
  `nosniff`, so nothing in them can run script on the app origin. Chrome and
  Firefox's PDF viewers both work under that policy.
- **Downloads.** The arrow button and `/part/…` always send
  `Content-Disposition: attachment` with a sanitized filename, `nosniff` and
  `CSP: sandbox`. The real Content-Type is sent only for PNG/JPEG/GIF/WebP whose
  bytes match. Everything else is `application/octet-stream`.
- **Paging.** Results are never unbounded: 50 threads per page. The "Older"
  link uses a keyset cursor (`before=<timestamp>&seen=<ids>`), so deep pages
  cost the same as page 1.

## Keyboard

`/` search · `j`/`k` move · `Enter` open · `Esc` back to list · `t` toggle theme

## License

MIT, see `LICENSE`.
