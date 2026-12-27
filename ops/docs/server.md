# Where Wavio runs: the website server

The facts the Wavio tasks need about the server Wavio runs on, copied on 2026-12-11 from
`JLD2015/server-assistant`'s `docs/servers/website/inventory.md` when the Wavio tasks moved here
(owner, 2026-12-11: "All of Wavio's tasks need to live on Wavio, not on server assistant. It
should be able to run independently of the other repos"). **This file is the record for
Wavio's parts of the server** (`hilpd`, the PWA, `wavio.dev` and its waitlist): the code audit
keeps it true (versions, what was deployed when). Never put secrets here.

The server itself (its OS, Caddy, firewall, backups, the Dalton Collective website) belongs to
the monthly website audit in `JLD2015/server-assistant`, which owns the server on the 1st of
each month: on the 1st, a Wavio task deploys nothing. Its house rules bind you too:

- **Caddy:** reload with `sudo systemctl reload caddy`; the admin socket is `/run/caddy/admin.sock`
  (no TCP 2019). Validate a new Caddyfile **as the `caddy` user**
  (`sudo -u caddy caddy validate --config <file> --adapter caddyfile`), never as root: validating
  opens the log files it names, so a root run creates them owned by root and the running Caddy
  (user `caddy`) then refuses the reload with `permission denied` (happened 2026-11-10, rolled back).
- **Nothing else of the server's is yours:** the Dalton Collective website (`/srv/dalton-website`,
  its database and CI deploys), UFW, SSH, sysctls and packages. A finding there goes in your run
  notes for the website audit; change none of it.

## Reaching it

| | |
|---|---|
| Gateway | `https://ops-web.daltoncollective.com` (Caddy site block → gateway on `127.0.0.1:8790`); installed 2026-11-09 (Caddy snippet `/etc/caddy/ops-gateway.caddy`, imported at the end of `/etc/caddy/Caddyfile`); token: network secret "Website server ops-gateway token" on the "Server" environment, and the same token as secret `ops-web.daltoncollective.com` on the "Wavio" environment (rotated 2026-12-09 15:03 UTC so both could hold it; old hash kept as `/root/ops-gateway-token.sha256.bak-20261209150301`; owner's card "Yes, rotate the ops-web gateway token") |
| Window | the 1st of each month, 01:45–07:45 SAST (`ops-gateway.timer`: `*-*-01 01:45:00 Africa/Johannesburg`, from 2026-12; was `*-*-01 11:15:00 UTC` from 2026-11-09), and since 2026-12-09 every Sunday 00:30–06:30 SAST for the weekly Wavio code audit (second line `OnCalendar=Sun *-*-* 00:30:00 Africa/Johannesburg`; owner, 2026-12-09: "go weekly"; backup of the unit before: `/root/ops-gateway.timer.bak-20261209`) |

How a run works through the gateway: `ops/docs/gateway.md`.

## Wavio on the server

| | |
|---|---|
| `hilpd.service` (Wavio Inbox) | **Added 2026-12-08** (owner-approved install, project "Human In The Loop Protocol"): the Wavio Inbox server, a static Go binary `/usr/local/bin/hilpd` from `JLD2015/wavio` (`docs/deploy.md`, host section; the inventory said `JLD2015/hilp`, its old name, corrected 2026-12-13, W-13), user `hilp` (system, uid 993), listening on `127.0.0.1:8787`; sandboxed unit `/etc/systemd/system/hilpd.service` (`MemoryMax=256M`, `ProtectSystem=strict`, writes only `/var/lib/hilp`); settings `/etc/hilp/hilpd.env` (root:hilp 0640; `HILP_PUBLIC_URL=https://inbox.wavio.dev`); data: one SQLite file `/var/lib/hilp/hilp.db` (hilp 700), holding the owner's Asks, devices, passkeys and the VAPID key. Caddy serves it from `/etc/caddy/hilp.caddy` (imported last in the Caddyfile; site `inbox.wavio.dev`, the PWA's files from `/srv/hilp/app`, the rest proxied to hilpd). DNS: A/AAAA `inbox.wavio.dev` in Cloudflare, DNS only. Caddy config before the install: `/root/caddy-before-wavio-202612081425`. Health: `systemctl is-active hilpd`; `curl -s https://inbox.wavio.dev/.well-known/hilp` returns JSON. Updates to hilpd and the PWA come from `JLD2015/wavio` (rebuild the binary, copy, restart), not from apt: since 2026-12-09 the weekly Wavio code audit (`tasks/wavio-code-audit.md`) builds, deploys and verifies them, with `.prev-<stamp>` copies for rollback; this audit checks their health, certificate and backup and deploys nothing |
| Wavio website (`wavio.dev`) | **Added 2026-12-08** (owner-approved, deployed through the gateway that day): `https://wavio.dev` (`www.wavio.dev` redirects 301 to it), static pages in `/srv/wavio-site` (built from `JLD2015/wavio` `site/`, commit `67efc62` on 2026-12-08; `d931e4f` since 2026-12-13); Caddy site block `/etc/caddy/wavio-site.caddy`, imported right after `hilp.caddy`; waitlist `wavio-waitlist.service` (`/usr/local/bin/wavio-waitlist`, user `wavio-site`, `127.0.0.1:8788`, `/api/waitlist`) appending to `/var/lib/wavio-site/waitlist.jsonl` (wavio-site 700): signups' email addresses, personal data, in the off-site backup since 2026-12-08 (Run it, below). Caddy config before the change: `/root/caddy-before-wavio-site-20261208154856`. Rebuild files: `site/deploy/` in `JLD2015/wavio`; the website project's `infra/` gains them in its PR of 2026-12-08 (until that merges, a `bootstrap.sh` rebuild would drop the import). Updates come from the wavio repository, not apt |
| Backups | The website audit's monthly off-site restic snapshot includes Wavio: `/var/backups/hilp` (a consistent copy made with `hilpd backup`, never the live `hilp.db` while hilpd runs), `/srv/hilp` and `/var/lib/wavio-site`. A deploy keeps its own `.prev-<stamp>` copies for rollback (`ops/tasks/code-audit.md`, step 5) |
| Deploys | Only the code audit deploys (Sundays, inside the window), from `main` of this repository |
| Live versions (code audit, 2026-12-27) | All from `main` `c4302e9` (PR 48), deployed 2026-12-27 00:01–00:02 UTC, built with Go 1.27.5 (`-trimpath -ldflags="-s -w"`, linux/amd64): `/usr/local/bin/hilpd` sha256 `6fa119ce…35f6b` (before: `f19dd97`, `1d631dcd…4028`); PWA `sw.js` `hilp-pwa-27`, `whats-new.json` id `2026-12-27-audit`; `/srv/wavio-site` built from `c4302e9`; `/usr/local/bin/wavio-waitlist` `4521d0c5…a079` (from `d931e4f`, source unchanged). Binaries, `/srv/hilp/app` and `/srv/wavio-site` are `root:root 755`. Rollback copies `.prev-20261227000129` and `.prev-20261226070725` (site: `.prev-20261224123541`; waitlist: `.prev-20261212235916`); pre-deploy DB copies `/var/backups/hilp/predeploy-<stamp>.db`. The database is at schema 4 since 2026-12-24: a `hilpd` from before `7404186` can't use it. Source: `ops/notes/code-audit/2026-12-27.md` |
| `/var/backups/hilp` | Created 2026-12-13 by the code audit (`hilp:hilp 700`, files `600`): it did not exist before, though the Backups row says the off-site snapshot includes it. Holds the audit's `predeploy-<stamp>.db` copies (`hilpd backup` as `hilp` with `/etc/hilp/hilpd.env` loaded). Whether a regular consistent copy is made there is the website audit's to settle |
