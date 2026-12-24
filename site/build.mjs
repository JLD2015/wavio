#!/usr/bin/env node
// Builds the website into site/dist. No dependencies: `node site/build.mjs`.
//
// 1. Copies site/src, filling in the {{tokens}} from site/brand.json. The
//    product's name and links live only in brand.json, so a rename is a
//    one-file change.
// 2. Publishes the standard: renders each version of the specification in
//    docs/spec (VERSIONS below) to site/dist/spec/, so the website always carries the
//    same text as the repository.
import { readFileSync, writeFileSync, mkdirSync, readdirSync, rmSync, copyFileSync, statSync, existsSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { dirname, extname, join, posix } from 'node:path';
import { fileURLToPath } from 'node:url';
import { render } from './md.mjs';

const root = dirname(fileURLToPath(import.meta.url));
const src = join(root, 'src');
const out = join(root, 'dist');
const docs = process.env.DOCS_DIR || join(root, '..', 'docs');   // DOCS_DIR: build against another checkout's docs
const brand = JSON.parse(readFileSync(join(root, 'brand.json'), 'utf8'));
const TEXT = new Set(['.html', '.css', '.js', '.svg', '.webmanifest', '.txt', '.xml']);

// The published standard: each version's folder under docs/ and under the
// site, then its pages in reading order (source, page name, sidebar label).
const VERSIONS = [
  { docs: 'spec/2.0', site: 'spec', name: '2.0', badge: '2.0 · Current', pages: [
    ['README.md', 'index.html', 'Overview and conventions'],
    ['agent-api.md', 'agent-api.html', 'Agent API'],
    ['client-api.md', 'client-api.html', 'Client API'],
    ['changes.md', 'changes.html', 'What changes'],
  ] },
  { docs: 'spec', site: 'spec/2027-01', name: '2027-01', badge: '2027-01 · Older', pages: [
    ['README.md', 'index.html', 'Overview and conventions'],
    ['agent-api.md', 'agent-api.html', 'Agent API'],
    ['client-api.md', 'client-api.html', 'Client API'],
    ['push-gateway.md', 'push-gateway.html', 'Push gateway API'],
  ] },
];
// Addresses that were published before, and where they went.
const MOVED = { 'spec/push-gateway.html': '2027-01/push-gateway.html' };

// In the addresses of the stylesheet and the script, so that a browser never
// shows a new page with the look it kept of an old one.
brand.build = createHash('sha256').update(readFileSync(join(src, 'styles.css'))).update(readFileSync(join(src, 'app.js'))).digest('hex').slice(0, 8);

const missing = new Set();
const fill = (text, extra = {}) => text.replace(/\{\{(\w+)\}\}/g, (m, key) => {
  if (key in extra) return extra[key];
  if (key in brand) return brand[key];
  missing.add(key);
  return m;
});

rmSync(out, { recursive: true, force: true });
(function walk(dir) {
  for (const name of readdirSync(join(src, dir))) {
    const rel = join(dir, name);
    if (name.startsWith('_')) continue;                      // templates
    if (statSync(join(src, rel)).isDirectory()) { walk(rel); continue; }
    mkdirSync(dirname(join(out, rel)), { recursive: true });
    if (!TEXT.has(extname(name)) || rel.startsWith('fonts')) { copyFileSync(join(src, rel), join(out, rel)); continue; }
    writeFileSync(join(out, rel), fill(readFileSync(join(src, rel), 'utf8')));
  }
})('');

// ---- The specification ----
const pages = VERSIONS.flatMap((v) => v.pages.map(([file, page, label]) => ({ v, file: `${v.docs}/${file}`, url: `${v.site}/${page}`, label })))
  .filter((p) => existsSync(join(docs, p.file)));
if (!pages.length) {
  console.warn('No specification found in docs/spec: the /spec/ pages were not built.');
} else {
  const template = readFileSync(join(src, '_spec.html'), 'utf8');
  const byFile = new Map(pages.map((p) => [p.file, p]));
  const folder = (url) => url.replace(/index\.html$/, '');
  // The address of one page as seen from another.
  const from = (p, q) => folder(posix.relative(posix.dirname(p.url), q.url)) || './';
  // Links between the documents stay inside the site; links to anything
  // else in the repository go to the repository.
  const link = (p) => (href) => {
    if (/^(https?:|mailto:|#)/.test(href)) return href;
    const [path, hash = ''] = href.split('#');
    const target = posix.join(posix.dirname(p.file), path);
    const to = byFile.has(target) ? from(p, byFile.get(target)) : `${brand.repoUrl}/blob/main/${posix.join('docs', target)}`;
    return to + (hash ? '#' + hash : '');
  };
  for (const p of pages) {
    const { html, title, headings } = render(readFileSync(join(docs, p.file), 'utf8'), link(p));
    const toc = headings.filter((h) => h.level === 2).map((h) => `<li><a href="#${h.id}">${h.text}</a></li>`).join('');
    const own = pages.filter((q) => q.v === p.v);
    const sidebar = own.map((q) => `<li><a href="${from(p, q)}"${q === p ? ' aria-current="page"' : ''}>${q.label}</a>${q === p && toc ? `<ul>${toc}</ul>` : ''}</li>`).join('');
    // The same page in the other version, or that version's overview.
    const versions = VERSIONS.map((v) => {
      const theirs = pages.filter((q) => q.v === v);
      const q = theirs.find((t) => posix.basename(t.url) === posix.basename(p.url)) || theirs[0];
      return q ? `<a href="${from(p, q)}"${v === p.v ? ' aria-current="true"' : ''}>${v.badge}</a>` : '';
    }).join('');
    const next = own[own.indexOf(p) + 1];
    const pager = next ? `<a class="next" href="${from(p, next)}"><small>Next</small>${next.label}</a>` : '';
    mkdirSync(dirname(join(out, p.url)), { recursive: true });
    writeFileSync(join(out, p.url), fill(template, {
      title: title || p.label, content: html, sidebar, versions, pager, path: folder(p.url), specVersion: p.v.name,
      root: '../'.repeat(p.url.split('/').length - 1), source: `${brand.repoUrl}/blob/main/docs/${p.file}`,
    }));
  }
  for (const [old, to] of Object.entries(MOVED)) {
    writeFileSync(join(out, old), `<!doctype html><meta charset="utf-8"><title>Moved</title><meta http-equiv="refresh" content="0; url=${to}"><link rel="canonical" href="${to}"><a href="${to}">This page has moved</a>\n`);
  }
  console.log(`Published ${pages.length} specification pages.`);
}

if (missing.size) { console.error('Unknown tokens: ' + [...missing].join(', ')); process.exit(1); }
console.log('Built ' + out);
