# Working on the server from a cloud task: ops-gateway

A cloud session can't SSH to the server Wavio runs on. You reach it through its **ops-gateway**,
`https://ops-web.daltoncollective.com` (`ops/docs/server.md`), which runs the commands you send
and returns their output (its design and install are in `JLD2015/server-assistant`,
`server/ops-gateway/README.md`; copied here 2026-12-11 from that repository's
`docs/ops-gateway.md`, which covers every server). It is only a way in: you do the work
yourself, command by command, as an administrator on SSH would. The server's house rules are in
`ops/docs/server.md`.

- **Auth is automatic.** The gateway's token is a network secret on the "Wavio" environment
  for `ops-web.daltoncollective.com` (the server audits' "Server" environment holds the same one:
  the gateway accepts one token); the egress proxy adds it. Never send, print or ask for it. A `401` means the secret is missing or wrong:
  a Wavio request to the owner (`ops/docs/asks.md`), not something to work around.
- **A second caller is expected** (owner, 2026-11-24): during a run, another client from the
  same cloud range (`160.79.106.0/24`) reads the audit lock and the recent `sudo` log about once
  a minute (a Claude session following the run). Don't ask about it again. Report it only if it
  changes something or calls from another range.
- **Window.** Open at the times in `ops/docs/server.md` (Sundays 00:30–06:30 SAST for the code
  audit, and the 1st of each month for the website audit, which owns the server then), or when
  the owner opens it by hand. Closed, it answers `502` from Caddy. `GET /v1/health` shows
  `closes_in_seconds`. When it closes, every
  `claude-ops` process is ended (a root command already running finishes on its own, but you
  lose its output). Start no change that can't finish and be checked before it closes.
- **You are `claude-ops`, with `sudo`.** Anything needing root: `sudo <command>` (Docker too,
  where a server has it). Your home is `/var/lib/ops-gateway`; the working directory of each command
  starts there, and nothing carries over between commands (use `cd /path && ...`).
- **Checking upstream versions changes nothing on the server.** Use the registries' and
  projects' web APIs (Docker Hub tags, GitHub releases, OSV), not `docker run` or `docker pull`
  of a newer image: that downloads it onto the server, which a dry run must not do.
- **Temporary files:** put working files you want to read back in `/var/lib/ops-gateway` (yours)
  or under `/root` (with sudo). Before the 2026-11-09 fix the gateway had a private `/tmp` and
  `/var/tmp`, so files Docker wrote there were invisible to your commands; if a server still
  shows that, its unit wasn't reinstalled. Remove what you created before you finish.
- **TLS from the cloud is not the real TLS.** The sandbox's egress proxy re-terminates every
  HTTPS connection, so certificates seen from the cloud are the proxy's. Check certificates
  from the server itself (e.g. `openssl s_client -connect 127.0.0.1:443 -servername <name>`).

## Calling it

```bash
GW=https://<the server's gateway address>
gw_health() { curl -sS -m 30 "$GW/v1/health"; }
# short command (default timeout 120 s, max 600); prints the JSON reply
gw_exec() { python3 -c 'import json,sys; print(json.dumps({"cmd": sys.argv[1], "timeout": int(sys.argv[2])}))' "$1" "${2:-120}" \
  | curl -sS -m 660 -H 'Content-Type: application/json' --data-binary @- "$GW/v1/exec"; }
# long command: returns {"id": ...}
gw_job() { python3 -c 'import json,sys; print(json.dumps({"cmd": sys.argv[1], "label": sys.argv[2]}))' "$1" "$2" \
  | curl -sS -m 60 -H 'Content-Type: application/json' --data-binary @- "$GW/v1/jobs"; }
gw_job_status() { curl -sS -m 60 "$GW/v1/jobs/$1?from=${2:-0}"; }
```

- Read the reply's `exit` and `output`; `truncated: true` means the middle was cut: narrow the
  command (`tail`, `grep`). Save large outputs to the scratchpad rather than keeping them in
  context.
- Use a **job** for anything that may pass ~2 minutes: package upgrades, image pulls, a
  `docker build`, backups, a long log scan. Poll every 30–60 seconds with `from=<next>` until
  `state` is `finished` (`lost` means the gateway restarted mid-job: check the result on the
  server before doing anything else).
- Multi-line scripts (a heredoc, a Python query) go in `cmd` as they are; `bash -c` runs them.
- `claude-ops` can't enter `/home/ubuntu` or `/root`: put any `cd` *inside* the `sudo`
  (`sudo bash -c 'cd /home/ubuntu && ...'`), or the command after `&&` silently never runs.
  Run the server's scripts the way cron did: as the same user, from their usual directory,
  with `umask 022`.

## Rules for every command

- **Never print a secret.** Don't `cat`, `grep` the values of, or `source` and echo: any
  `.env` or `*.env` file, `/etc/restic-env`, `/etc/*-healthcheck-url`, the secret files each
  `ops/docs/server.md` names, `/etc/ops-gateway/token.sha256`, `site_config.json`, `acme.json`, certificate
  private keys, SSH private keys. Don't run
  `docker inspect` without a `--format` that leaves out `.Config.Env`; don't run
  `docker compose config` without `--images` or `--services`; don't print `env` inside
  containers. To check a setting, print only its name or test it (`grep -c '^NAME=' file`,
  `stat -c '%a %U:%G'`). Mask anything secret-looking before it reaches your log or report. If
  a secret does come back in an output, don't copy it anywhere and tell the owner which command
  showed it (not the value).
- **Read before you change.** Know the current state and how you'd undo the change before
  making it (`ops/README.md`, Always).
- **The server's house rules** (`ops/docs/server.md`) come first: they record what that server's
  own project has learned the hard way.
- **One thing at a time.** Don't start a change while a backup tool, a build or apt/dpkg is
  still running (`pgrep -af` first, in its own call). Commands reach the server wrapped in
  `bash -c "<your command>"`, so a `pgrep -f` inside the same command matches that whole
  command line: its own pattern (unless written `"[b]ackup.sh"`) and every program the command
  goes on to run (on 2026-11-10 a `pgrep -af "[r]estic"` guard in the same job as
  `restic backup` stopped the website backup). Check in a separate call, then run the command.

## Rebooting

Before a reboot: `sudo touch /etc/ops-gateway/reopen-after-boot`, note what the server's
`ops/docs/server.md` says must be brought back after a boot, then `sudo systemctl reboot`. The gateway reopens by
itself shortly after boot (usually 1–3 minutes), for a fresh 6 hours. Poll `/v1/health` every
minute for up to 20 minutes; if it never comes back, send a Wavio alert. A reboot without the
marker leaves the gateway closed. No automatic recovery runs after a boot (owner decision): do
the recovery yourself, as `ops/docs/server.md` describes. Plan a reboot as the last change.
