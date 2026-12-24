# The website

The landing page and the published specification. Plain HTML, CSS and a little JavaScript:
no framework, no third-party code, and a build step with no dependencies.

```sh
node site/build.mjs                       # writes site/dist
python3 -m http.server -d site/dist 8000  # look at it on http://localhost:8000
```

| Path | What it is |
| --- | --- |
| `brand.json` | The product's name, protocol version and links. **A rename is a change to this one file**: every page takes the name from here (`{{name}}` in the sources) |
| `src/index.html`, `src/styles.css`, `src/app.js` | The landing page. It opens by asking the visitor a question the way an agent would, and takes an answer (approve, ask back, later, decline). After that: black type on white, hairlines, one blue for what can be pressed. The phones are drawn in HTML and CSS from the app's own design (`deploy/pwa`), with made-up example data |
| `src/_spec.html` | The template of the specification pages |
| `build.mjs`, `md.mjs` | The build: fills in the brand, and renders the standard in `docs/spec/` to `dist/spec/`, so the website always carries the same text as the repository. `md.mjs` is a small Markdown renderer for the subset the documents use |
| `src/fonts/` | Inter (SIL Open Font License), used where the system has no San Francisco |
| `waitlist/` | The service behind the waitlist's form |
| `screenshots/` | How it looks on desktop and on a phone, light and dark |

The pages published under `/spec/` are listed in `VERSIONS` in `build.mjs`: HILP 2.0
(`docs/spec/2.0/`), which Wavio runs, at `/spec/`, and 2027-01, the version before it, at `/spec/2027-01/`.

## The waitlist

The Cloud section's form posts the address to `waitlistUrl` (`/api/waitlist`). Behind it is
`site/waitlist`, a small Go service with no dependencies that appends each new address to a
file and does nothing else, so no third party sees the addresses:

```sh
CGO_ENABLED=0 go build -o waitlist ./site/waitlist
WAITLIST_FILE=/var/lib/wavio-site/waitlist.jsonl WAITLIST_ADDR=127.0.0.1:8788 ./waitlist
```

## Deploying

`site/dist` is a plain folder of files for any web server. `site/deploy/` has what wavio.dev
itself uses: a Caddy site block (`wavio-site.caddy`) and the waitlist's systemd unit
(`wavio-waitlist.service`).
