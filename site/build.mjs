#!/usr/bin/env node
// Builds the website into site/dist. No dependencies: `node site/build.mjs`.
//
// 1. Copies site/src, filling in the {{tokens}} from site/brand.json. The
//    product's name and links live only in brand.json, so a rename is a
//    one-file change.
// 2. Publishes the standard: renders the specification in docs/spec (the
//    PAGES below) to site/dist/spec/, so the website always carries the
//    same text as the repository.
import { readFileSync, writeFileSync, mkdirSync, readdirSync, rmSync, copyFileSync, statSync, existsSync } from 'node:fs';
import { dirname, extname, join, basename } from 'node:path';
import { fileURLToPath } from 'node:url';
import { render } from './md.mjs';

const root = dirname(fileURLToPath(import.meta.url));
const src = join(root, 'src');
const out = join(root, 'dist');
const docs = process.env.DOCS_DIR || join(root, '..', 'docs');   // DOCS_DIR: build against another checkout's docs
const brand = JSON.parse(readFileSync(join(root, 'brand.json'), 'utf8'));
const TEXT = new Set(['.html', '.css', '.js', '.svg', '.webmanifest', '.txt', '.xml']);

// The published standard, in reading order: source under docs/, page name
// under /spec/, and the label in the sidebar.
const PAGES = [
  { file: 'spec/README.md', page: 'index.html', label: 'Overview and conventions' },
  { file: 'spec/agent-api.md', page: 'agent-api.html', label: 'Agent API' },
  { file: 'spec/client-api.md', page: 'client-api.html', label: 'Client API' },
  { file: 'spec/push-gateway.md', page: 'push-gateway.html', label: 'Push gateway API' },
];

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
const pages = PAGES.filter((p) => existsSync(join(docs, p.file)));
if (!pages.length) {
  console.warn('No specification found in docs/spec: the /spec/ pages were not built.');
} else {
  const template = readFileSync(join(src, '_spec.html'), 'utf8');
  const byFile = new Map(pages.map((p) => [basename(p.file), p.page === 'index.html' ? './' : p.page]));
  // Links between the documents stay inside the site; links to anything
  // else in the repository go to the repository.
  const link = (file) => (href) => {
    if (/^(https?:|mailto:|#)/.test(href)) return href;
    const [path, hash = ''] = href.split('#');
    const name = basename(path);
    if (!path.includes('/') && byFile.has(name)) return byFile.get(name) + (hash ? '#' + hash : '');
    const parts = (dirname(file) + '/' + path).split('/').reduce((a, p) => (p === '..' ? a.slice(0, -1) : p === '.' || !p ? a : [...a, p]), []);
    return `${brand.repoUrl}/blob/main/docs/${parts.join('/')}${hash ? '#' + hash : ''}`;
  };
  mkdirSync(join(out, 'spec'), { recursive: true });
  pages.forEach((p, n) => {
    const { html, title, headings } = render(readFileSync(join(docs, p.file), 'utf8'), link(p.file));
    const toc = headings.filter((h) => h.level === 2).map((h) => `<li><a href="#${h.id}">${h.text}</a></li>`).join('');
    const sidebar = pages.map((q) => `<li><a href="${q.page === 'index.html' ? './' : q.page}"${q === p ? ' aria-current="page"' : ''}>${q.label}</a>${q === p && toc ? `<ul>${toc}</ul>` : ''}</li>`).join('');
    const next = pages[n + 1];
    const pager = next ? `<a class="next" href="${next.page}"><small>Next</small>${next.label}</a>` : '';
    writeFileSync(join(out, 'spec', p.page), fill(template, {
      title: title || p.label, content: html, sidebar, pager, path: p.page === 'index.html' ? '' : p.page,
      source: `${brand.repoUrl}/blob/main/docs/${p.file}`,
    }));
  });
  console.log(`Published ${pages.length} specification pages.`);
}

if (missing.size) { console.error('Unknown tokens: ' + [...missing].join(', ')); process.exit(1); }
console.log('Built ' + out);
