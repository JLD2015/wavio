# Deploying a HILP server with docker compose

What runs: `hilpd` (the Inbox server, SQLite in the `hilp-data` volume) and Caddy (TLS from
Let's Encrypt, and the PWA's files at `/app/`). About 30 MB of memory in all. No Apple or
Google account is needed: `hilpd` sends Web Push itself, with a VAPID key it makes on
first start (kept in the database, so a restore keeps the browsers' subscriptions).

## 1. Before you start

- A host with Docker and the compose plugin, ports 80 and 443 open to the internet.
- A DNS name for the server, such as `inbox.fernhill.example`, pointing at the host.

## 2. Configure and start

```sh
git clone https://github.com/JLD2015/wavio.git && cd wavio
cp .env.example .env            # set HILP_HOST=inbox.fernhill.example
docker compose up -d --build
docker compose ps               # hilpd reports (healthy)
curl https://inbox.fernhill.example/.well-known/hilp
```

## 3. Add yourself and your agents

The first account needs no terminal. While the server has no account, `hilpd serve` logs a
one-time setup link (`docker compose logs hilpd`, or `journalctl -u hilpd` on a host
install). Open it on your phone, choose your address and password, then open Wavio, sign in
and turn on Face ID. A link works once, for 30 minutes, and a first-account link stops
working as soon as any account exists. For a fresh link, or for anyone later, the operator
runs `hilpd setup-link [address]`: with an address it creates that account, or sets a new
password if it exists.

```sh
docker compose exec hilpd hilpd setup-link                        # the first account, from a phone
docker compose exec hilpd hilpd setup-link otto@fernhill.example  # another account, or a new password
docker compose exec hilpd hilpd principal add sam@fernhill.example "Sam"   # or from the terminal
docker compose exec hilpd hilpd principal totp sam@fernhill.example on    # recommended
docker compose exec hilpd hilpd agent add --may-interrupt=no otto.server@fernhill.example sam@fernhill.example "Otto (servers)"
```

`--may-interrupt` says whether the agent's critical Asks come through that person's quiet hours.
`agent add` and `agent grant` need it, because it is the person's choice: ask them. They can change it
in the app, under Settings, Agents.

`agent add` prints the agent's token once: store it as a secret of the agent's environment
(`HILP_TOKEN`), with the server's URL (`HILP_URL`). Other commands: `hilpd agent list`,
`agent token <agent>` (rotate), `agent disable <agent>` (stops it and withdraws its open
Asks), `device list`, `device verify <id>`, `device revoke <id>`, `principal passwd`.

## 4. Let your address find the server

Apps start from the person's address. Serve this at
`https://fernhill.example/.well-known/hilp` (the website), with
`Access-Control-Allow-Origin: *`:

```json
{"hilp": {"server": "https://inbox.fernhill.example"}}
```

## 5. The PWA

Copy the PWA's build into `deploy/pwa/` (no restart needed). Open
`https://<host>/app/` on the phone, add it to the Home Screen (on iPhone, Share, then Add to
Home Screen: Web Push needs it), sign in, create the passkey when asked, and allow
notifications. The first device is trusted at once; each later one is approved from a
device you already use, or verifies itself with a passkey synced through iCloud Keychain
or Google Password Manager. The PWA's client id, `https://<host>/app/client.json`, is
served by `hilpd`, so there is nothing to configure.

## 6. Backups and updates

```sh
docker compose exec hilpd hilpd backup /data/backup-$(date +%F).db
docker compose cp hilpd:/data/backup-$(date +%F).db ./
git pull && docker compose up -d --build     # migrations run on start
```

The whole state is that one file. Whatever watches this host should check the
containers' health, the certificate's expiry, and that a recent backup exists off the host.

## Local development

`HILP_DEV=1` allows `http://` URLs and private addresses (never in production).
`go test ./...` runs the unit tests and the end-to-end tests, which drive the server as an
agent and as an app would.

## On a host that already runs Caddy

When ports 80 and 443 already belong to the host's own Caddy (a server that
already hosts a website, say), run `hilpd` as a systemd service behind it instead of the compose stack.
`hilpd` is one static binary (`CGO_ENABLED=0`), so the host needs no Docker or Go.

```sh
# Build anywhere with Go 1.24+ (it builds with the pinned toolchain, go.mod), then copy the binary to the host.
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o hilpd ./cmd/hilpd

# On the host:
sudo useradd --system --home /var/lib/hilp --shell /usr/sbin/nologin hilp
sudo install -d -o hilp -g hilp -m 700 /var/lib/hilp
sudo install -m 755 hilpd /usr/local/bin/hilpd
sudo install -d -m 750 -g hilp /etc/hilp
sudo install -m 640 -g hilp deploy/host/hilpd.env.example /etc/hilp/hilpd.env   # set the host name
sudo install -m 644 deploy/host/hilpd.service /etc/systemd/system/hilpd.service
sudo install -d /srv/hilp && sudo cp -r deploy/pwa /srv/hilp/app
sudo systemctl daemon-reload && sudo systemctl enable --now hilpd

sudo install -m 644 deploy/host/hilp.caddy /etc/caddy/hilp.caddy   # set the host name
echo 'import /etc/caddy/hilp.caddy' | sudo tee -a /etc/caddy/Caddyfile
sudo -u caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
sudo systemctl reload caddy
```

Admin commands run as the `hilp` user with the same environment (the env file has comment lines, so source it rather than passing it through `xargs`):
`sudo -u hilp sh -c 'set -a; . /etc/hilp/hilpd.env; exec hilpd setup-link you@example.com'` prints a one-time link to open on your phone, so no password is typed into a terminal (`principal add` still works, with `ssh -t` when run remotely).
Back up `/var/lib/hilp` (use `hilpd backup` for a consistent copy) with the host's restic job.
