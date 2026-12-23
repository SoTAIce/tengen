// A small Markdown renderer for agent answers. It builds DOM nodes with the h
// it is given and never touches HTML, so nothing an agent writes can run.

const INLINE = new RegExp([
  /(?<tick>`+)(?<code>[\s\S]*?[^`])\k<tick>(?!`)/,
  /!?\[(?<label>[^\]]*)\]\((?<url>[^)\s]+)(?:\s+"[^"]*")?\)/,
  /\*\*(?<bold>\S(?:[\s\S]*?\S)?)\*\*/,
  /(?<![*\w])\*(?<em>[^*\s](?:[^*]*[^*\s])?)\*(?!\w)/,
  /(?<!\w)_(?<em2>[^_\s](?:[^_]*[^_\s])?)_(?!\w)/,
  /~~(?<del>.+?)~~/,
  /(?<bare>https?:\/\/[^\s<>()`"'，。；：！？）】」]*[^\s<>()`"'，。；：！？）】」.,;:!?*])/,
].map((r) => r.source).join('|'), 'g');

const ITEM = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/;
const FENCE = /^\s*(`{3,}|~{3,})/;
const HEAD = /^ {0,3}(#{1,6})\s+(.+?)\s*#*$/;
const RULE = /^ {0,3}([-*_])(\s*\1){2,}\s*$/;
const DIVIDER = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;
const indentOf = (s) => s.match(/^\s*/)[0].replace(/\t/g, '    ').length;

export default function markdown(text, h) {
  const link = (url, kids) => (/^https?:\/\//i.test(url)
    ? h('a', { href: url, target: '_blank', rel: 'noopener noreferrer' }, kids)
    : h('code', {}, kids)); // agents link to local files, which a page cannot open

  function inline(s) {
    const out = [];
    let at = 0;
    for (const m of s.matchAll(INLINE)) {
      const g = m.groups;
      out.push(s.slice(at, m.index));
      at = m.index + m[0].length;
      if (g.code != null) out.push(h('code', {}, g.code.replace(/^ (.+) $/, '$1')));
      else if (g.url != null) out.push(link(g.url, g.label || g.url));
      else if (g.bold != null) out.push(h('strong', {}, inline(g.bold)));
      else if (g.em != null || g.em2 != null) out.push(h('em', {}, inline(g.em ?? g.em2)));
      else if (g.del != null) out.push(h('del', {}, inline(g.del)));
      else out.push(link(g.bare, g.bare));
    }
    out.push(s.slice(at));
    return out.filter((x) => x !== '');
  }

  const cells = (row) => row.trim().replace(/^\||\|$/g, '').split(/(?<!\\)\|/).map((c) => inline(c.trim().replace(/\\\|/g, '|')));

  function list(lines, from) {
    const [, , mark] = lines[from].match(ITEM);
    const base = indentOf(lines[from]);
    const ordered = /\d/.test(mark);
    const items = [];
    let i = from;
    while (i < lines.length) {
      const m = lines[i].match(ITEM);
      if (!m || indentOf(lines[i]) > base + 1 || indentOf(lines[i]) < base || /\d/.test(m[2]) !== ordered) break;
      const body = [m[3].replace(/^\[ \]\s/, '☐ ').replace(/^\[[xX]\]\s/, '☑ ')];
      for (i++; i < lines.length; i++) {
        const next = lines[i + 1];
        if (!lines[i].trim()) {
          if (next == null || !next.trim() || indentOf(next) <= base) break;
          body.push('');
        } else if (indentOf(lines[i]) > base + 1) body.push(lines[i].replace(/\t/g, '    ').slice(base + 2));
        else if (ITEM.test(lines[i]) || FENCE.test(lines[i]) || HEAD.test(lines[i])) break;
        else body.push(lines[i].trim());
      }
      const kids = blocks(body);
      items.push(h('li', {}, kids[0]?.tagName === 'P' ? [[...kids[0].childNodes], kids.slice(1)] : kids));
      if (!lines[i]?.trim() && lines[i + 1] && ITEM.test(lines[i + 1])) i++; // a blank line between items
    }
    return [h(ordered ? 'ol' : 'ul', ordered ? { start: parseInt(mark, 10) } : {}, items), i];
  }

  function blocks(lines) {
    const out = [];
    let para = [];
    const flush = () => {
      if (para.length) out.push(h('p', {}, para.flatMap((l, i) => (i ? [h('br'), ...inline(l)] : inline(l)))));
      para = [];
    };
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const fence = line.match(FENCE);
      if (fence) {
        flush();
        const code = [];
        const drop = indentOf(line);
        for (i++; i < lines.length && !(lines[i].trim().startsWith(fence[1]) && !lines[i].trim().slice(fence[1].length).trim()); i++) {
          code.push(lines[i].slice(Math.min(drop, indentOf(lines[i]))));
        }
        out.push(h('pre', {}, h('code', {}, code.join('\n'))));
      } else if (!line.trim()) flush();
      else if (HEAD.test(line)) {
        flush();
        const [, marks, title] = line.match(HEAD);
        out.push(h('h' + Math.min(marks.length + 2, 6), {}, inline(title)));
      } else if (RULE.test(line)) { flush(); out.push(h('hr')); }
      else if (/^\s*>/.test(line)) {
        flush();
        const quote = [];
        for (; i < lines.length && /^\s*>/.test(lines[i]); i++) quote.push(lines[i].replace(/^\s*> ?/, ''));
        i--;
        out.push(h('blockquote', {}, blocks(quote)));
      } else if (line.includes('|') && lines[i + 1]?.includes('-') && DIVIDER.test(lines[i + 1])) {
        flush();
        const head = cells(line);
        const rows = [];
        for (i += 2; i < lines.length && lines[i].includes('|') && lines[i].trim(); i++) rows.push(cells(lines[i]));
        i--;
        out.push(h('div', { className: 'table' }, h('table', {},
          h('thead', {}, h('tr', {}, head.map((c) => h('th', {}, c)))),
          h('tbody', {}, rows.map((r) => h('tr', {}, head.map((_, n) => h('td', {}, r[n] || []))))))));
      } else if (ITEM.test(line)) {
        flush();
        const [el, next] = list(lines, i);
        out.push(el);
        i = next - 1;
      } else para.push(line.trim());
    }
    flush();
    return out;
  }

  return h('div', { className: 'md' }, blocks(String(text).replace(/\r\n?/g, '\n').split('\n')));
}
