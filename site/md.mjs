// A small Markdown renderer for the specification pages: the subset the
// documents in docs/ use (headings, paragraphs, lists, tables, fenced code,
// block quotes, links, emphasis, inline code). No dependencies.

const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
const escAttr = (s) => esc(s).replace(/"/g, '&quot;');

export function slug(text) {
  return text.toLowerCase().replace(/<[^>]+>/g, '').replace(/&[a-z]+;/g, '').replace(/[^\w\s-]/g, '').trim().replace(/\s+/g, '-');
}

function inline(src, link) {
  const held = [];
  const hold = (html) => `\u0000${held.push(html) - 1}\u0000`;
  let s = src.replace(/(`+)([\s\S]*?[^`])\1(?!`)/g, (_, _t, code) => hold(`<code>${esc(code.trim())}</code>`));
  s = esc(s);
  s = s.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (_, text, href) => {
    const url = link(href);
    const ext = /^https?:/.test(url) ? ' rel="noopener"' : '';
    return hold(`<a href="${escAttr(url)}"${ext}>`) + text + hold('</a>');
  });
  s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  s = s.replace(/(^|[\s(])\*([^*\s][^*]*)\*(?=[\s).,;:!?]|$)/g, '$1<em>$2</em>');
  s = s.replace(/(^|[\s(])_([^_\s][^_]*)_(?=[\s).,;:!?]|$)/g, '$1<em>$2</em>');
  return s.replace(/\u0000(\d+)\u0000/g, (_, i) => held[+i]);
}

function highlight(code, lang) {
  const html = esc(code);
  if (lang !== 'json') return html;
  return html.replace(/("(?:[^"\\]|\\.)*")(\s*:)?/g, (_, str, colon) =>
    colon ? `<span class="c-p">${str}</span>${colon}` : `<span class="c-s">${str}</span>`);
}

const ITEM = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
const cells = (row) => row.trim().replace(/^\||\|$/g, '').split(/(?<!\\)\|/).map((c) => c.trim().replace(/\\\|/g, '|'));

function blocks(lines, ctx) {
  const out = [];
  let i = 0;
  const para = [];
  const flush = () => { if (para.length) { out.push(`<p>${inline(para.join(' '), ctx.link)}</p>`); para.length = 0; } };
  while (i < lines.length) {
    const line = lines[i];
    if (!line.trim()) { flush(); i++; continue; }

    const fence = line.match(/^\s*(```+|~~~+)\s*(\w*)/);
    if (fence) {
      flush();
      const body = [];
      for (i++; i < lines.length && !lines[i].trim().startsWith(fence[1]); i++) body.push(lines[i]);
      i++;
      const indent = Math.min(...body.filter((l) => l.trim()).map((l) => l.match(/^ */)[0].length), 99);
      const code = body.map((l) => l.slice(Math.min(indent, l.length))).join('\n');
      const lang = fence[2] || '';
      out.push(`<pre${lang ? ` data-lang="${escAttr(lang)}"` : ''}><code>${highlight(code, lang)}</code></pre>`);
      continue;
    }

    const h = line.match(/^(#{1,6})\s+(.*?)\s*#*$/);
    if (h) {
      flush();
      const level = h[1].length;
      const html = inline(h[2], ctx.link);
      let id = slug(html);
      while (ctx.ids.has(id)) id += '-';
      ctx.ids.add(id);
      ctx.headings.push({ level, id, text: html.replace(/<[^>]+>/g, '') });
      out.push(level === 1 ? `<h1>${html}</h1>` : `<h${level} id="${id}"><a class="anchor" href="#${id}">${html}</a></h${level}>`);
      i++; continue;
    }

    if (/^\s*\|/.test(line) && i + 1 < lines.length && /^\s*\|?\s*:?-{2,}/.test(lines[i + 1])) {
      flush();
      const head = cells(line);
      const rows = [];
      for (i += 2; i < lines.length && /^\s*\|/.test(lines[i]); i++) rows.push(cells(lines[i]));
      // A first column of sentences shares the width; one of names stays on one line.
      const even = rows.some((r) => r[0].length > 40) ? ' even' : '';
      out.push(`<div class="table${even}">` + '<table><thead><tr>' + head.map((c) => `<th>${inline(c, ctx.link)}</th>`).join('') + '</tr></thead><tbody>' +
        rows.map((r) => '<tr>' + r.map((c) => `<td>${inline(c, ctx.link)}</td>`).join('') + '</tr>').join('') + '</tbody></table></div>');
      continue;
    }

    if (/^\s*>/.test(line)) {
      flush();
      const body = [];
      for (; i < lines.length && /^\s*>/.test(lines[i]); i++) body.push(lines[i].replace(/^\s*>\s?/, ''));
      out.push(`<blockquote>${blocks(body, ctx)}</blockquote>`);
      continue;
    }

    if (/^\s*([-*_])\s*(\1\s*){2,}$/.test(line)) { flush(); out.push('<hr>'); i++; continue; }

    const first = line.match(ITEM);
    if (first) {
      flush();
      const base = first[1].length;
      const ordered = /\d/.test(first[2]);
      const items = [];
      while (i < lines.length) {
        const m = lines[i].match(ITEM);
        if (!m || m[1].length !== base || /\d/.test(m[2]) !== ordered) break;
        const width = lines[i].length - m[3].length;
        const body = [m[3]];
        for (i++; i < lines.length; i++) {
          const l = lines[i];
          if (!l.trim()) {
            const next = lines.slice(i + 1).find((x) => x.trim());
            if (next && next.match(/^ */)[0].length > base) { body.push(''); continue; }
            break;
          }
          const ind = l.match(/^ */)[0].length;
          if (ind <= base && (ITEM.test(l) || /^\s*(#{1,6}\s|```|\||>)/.test(l))) break;
          body.push(ind >= width ? l.slice(width) : l.trimStart());
        }
        let html = blocks(body, ctx);
        if (/^<p>[\s\S]*<\/p>$/.test(html) && html.indexOf('<p>', 1) < 0) html = html.slice(3, -4);
        items.push(`<li>${html}</li>`);
      }
      const start = ordered && first[2].replace(/\D/g, '') !== '1' ? ` start="${first[2].replace(/\D/g, '')}"` : '';
      out.push(ordered ? `<ol${start}>${items.join('')}</ol>` : `<ul>${items.join('')}</ul>`);
      continue;
    }

    para.push(line.trim());
    i++;
  }
  flush();
  return out.join('\n');
}

// Returns { html, title, headings }. `link` rewrites each link's address.
export function render(markdown, link = (href) => href) {
  const ctx = { link, ids: new Set(), headings: [] };
  const html = blocks(markdown.replace(/\r\n?/g, '\n').split('\n'), ctx);
  const h1 = ctx.headings.find((x) => x.level === 1);
  return { html, title: h1 ? h1.text : '', headings: ctx.headings };
}
