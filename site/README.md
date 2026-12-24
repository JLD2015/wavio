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
| `src/index.html`, `src/styles.css`, `src/app.js` | The landing page (*Design*, below) |
| `src/app/`, `renders.mjs` | The pictures of the app, and the script that takes them from the app itself (*The pictures of the app*, below) |
| `src/_spec.html` | The template of the specification pages |
| `build.mjs`, `md.mjs` | The build: fills in the brand, and renders the standard in `docs/spec/` to `dist/spec/`, so the website always carries the same text as the repository. `md.mjs` is a small Markdown renderer for the subset the documents use |
| `src/fonts/` | Inter (SIL Open Font License), used where the system has no San Francisco |
| `waitlist/` | The service behind the waitlist's form |
| `screenshots/` | How it looks on a desktop and on a phone |

The pages published under `/spec/` are listed in `VERSIONS` in `build.mjs`: HILP 2.0
(`docs/spec/2.0/`), which Wavio runs, at `/spec/`, and 2027-01, the version before it, at `/spec/2027-01/`.

## Design

Redesigned from the ground up on 2026-12-24, at the owner's request, to match the app. One idea
carries the page, and it is the mark's own: **the wave is your agents, the blue dot is you.**

- **The question ends at you.** In the opening scene the wave runs into the full stop of "You
  decide", and that full stop is a button: each press answers a question, the answer runs back
  up the wave, and after five of them the line lies flat.
- **The dot is the full stop of every headline.** Between headlines it rides down the edge of the
  page (`.rider`), and in the last scene it grows until it is the page.
- **Scenes, not sections.** A phone with real screens, moved by scrolling; a slip to sign and then
  tamper with, whose wave is drawn from its SHA-256 digest; one night from 23:00 to 07:00.
- **Ink, and one blue** that means "you" or "your move". Red appears for what can't wait and for a
  refused slip. No cards, gradients, badges or small capitals. Day and night meet along a wave.
- The landing page goes from day to night by itself, so it looks the same in light and dark mode.
  The specification pages follow the reader's setting.
- **With Reduce Motion, or without the script,** every scene is laid out at once as plain text and
  pictures. Everything interactive works with a keyboard.

## The pictures of the app

`renders.mjs` signs in to a local `hilpd` as a made-up person, has made-up agents ask, and
photographs the app; its first lines say how to run it. Then:

```sh
cd /tmp/renders
for f in list signed next quiet pay-nav pay-dock pay-long; do cwebp -q 88 -resize 982 0 $f.png -o $f.webp; done
mv pay-long.webp pay.webp; cwebp -q 86 -resize 2560 0 wide.png -o wide.webp   # all of them go in site/src/app/
```

`pay-long` is the whole Ask without its bars, and `pay-nav` and `pay-dock` are the bars: the page
puts them back together so that the Ask scrolls inside the phone.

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
