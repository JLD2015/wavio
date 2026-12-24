# Wavio

**Agents ask. You decide.** Wavio is the inbox where your AI agents ask for answers and
approvals. An agent sends an Ask to your own server; you answer in the app with one tap, and
what moves money is signed with Face ID or a fingerprint (a passkey); the agent reads the
answer at its next run.

Wavio speaks **HILP**, the Human-In-the-Loop Protocol: an open protocol, so any agent and any
app can work with any server. This repository holds the protocol's specification, the
reference server (`hilpd`) and the web app.

- Website and the published standard: <https://wavio.dev>
- Status: draft protocol (version `2027-01`) with a working reference server and app. The next
  version, [HILP 2.0](docs/spec/2.0/README.md), is written down but not built.

## What is here

| Path | What it is |
| --- | --- |
| [`docs/spec/`](docs/spec/) | The specification: [conventions and states](docs/spec/README.md), the [Agent API](docs/spec/agent-api.md), the [Client API](docs/spec/client-api.md) (what the app is built from) and the optional [push gateway API](docs/spec/push-gateway.md) for native apps |
| [`docs/decisions.md`](docs/decisions.md) | The choices this version made, and why |
| [`docs/deploy.md`](docs/deploy.md) | Deploying with docker compose or behind your own web server, adding people and agents, push, backups |
| `cmd/hilpd` | The Inbox server and its admin commands |
| `internal/` | `model` (messages and validation), `server` (APIs, sign-in, delivery, push), `webauthn` (passkeys), `webpush` (RFC 8291 and VAPID), `jcs` (RFC 8785), `crypto` (keys, passwords, TOTP, PKCE), `store` (SQLite) |
| `compose.yaml`, `Dockerfile`, `deploy/` | The compose stack: the server, and Caddy for TLS and the app's files (`deploy/pwa/`, served at `/app/`) |
| [`site/`](site/) | The website: the landing page, the specification pages built from `docs/spec/`, and the waitlist's small service |

## Run it

```sh
git clone https://github.com/JLD2015/wavio.git && cd wavio
cp .env.example .env     # set HILP_HOST
docker compose up -d --build
docker compose logs hilpd   # open the one-time setup link on your phone to create your account
docker compose exec hilpd hilpd agent add bot@example.com you@example.com "My agent"
```

Details in [`docs/deploy.md`](docs/deploy.md).

## Develop

Go 1.24 or newer (it fetches the pinned toolchain, Go 1.27.5, by itself), no C toolchain needed (pure-Go SQLite).

```sh
go test ./...            # unit tests and end-to-end tests (an agent and an app against a live server)
HILP_DEV=1 HILP_PUBLIC_URL=http://localhost:8080 HILP_DB=./dev.db go run ./cmd/hilpd serve
```

## Licence

Wavio is free software under the [GNU Affero General Public License, version 3](LICENSE).
The protocol is open: anyone may implement the specification in `docs/spec/`, in software
under any licence.
