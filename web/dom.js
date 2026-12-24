// Drawing without starting over: what has not changed stays the same element,
// so movement, focus and selections survive while agents work.

export function h(tag, props = {}, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k in el && k !== 'list' && k !== 'style') el[k] = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  el.append(...kids.flat(Infinity).filter((k) => k != null && k !== false && k !== ''));
  return el;
}

// paint replaces what is in el, but only if it looks different.
export function paint(el, ...kids) {
  const next = h('div', {}, kids);
  if (next.innerHTML === el.innerHTML) return;
  const stops = () => [...el.querySelectorAll('button, input, select')];
  const at = el.contains(document.activeElement) ? stops().indexOf(document.activeElement) : -1;
  el.replaceChildren(...next.childNodes);
  if (at >= 0) stops()[at]?.focus({ preventScroll: true });
}

// keep brings the children of el in line with a list of [key, look, make].
// make gets the present element of that key and may return it again. It is
// only called when look has changed. What is added later moves in.
export function keep(el, list) {
  const old = el.kept, now = new Map();
  let at = el.firstChild, added = 0;
  for (const [key, look, make] of list) {
    const was = old?.get(key);
    const node = was && was.look === look ? was.node : make(was?.node);
    if (was && was.node !== node) {
      if (at === was.node) at = node;
      was.node.replaceWith(node);
    }
    if (!was && old) { node.classList.add('nw'); added++; }
    if (node === at) at = at.nextSibling;
    else el.insertBefore(node, at);
    now.set(key, { look, node });
  }
  if (old) for (const [key, was] of old) if (now.get(key)?.node !== was.node && was.node.parentNode === el) was.node.remove();
  el.kept = now;
  return added;
}

export const calm = () => matchMedia('(prefers-reduced-motion: reduce)').matches;

// fold is a part whose height moves when it opens and closes.
export function fold(on, ...kids) {
  const el = h('div', { className: 'clp' + (on ? ' on' : '') }, h('div', {}, kids));
  el.inert = !on;
  return el;
}
export const setFold = (el, on) => { el.classList.toggle('on', !!on); el.inert = !on; };

// swap puts another text in the same place: the old one leaves upwards. Each
// stays for a moment, and of several in a row only the last is shown.
export const swapper = (cls = '') => h('span', { className: 'swap ' + cls });
export function swap(el, text) {
  if (el.want === text) return;
  el.want = text;
  const go = () => {
    el.timer = 0;
    if (el.shown === el.want) return;
    el.shown = el.title = el.want;
    el.since = Date.now();
    if (!el.childElementCount || calm()) return el.replaceChildren(h('span', {}, el.want));
    for (const x of el.querySelectorAll('.out')) x.remove();
    const old = el.lastElementChild;
    old.className = 'out';
    old.addEventListener('animationend', () => old.remove());
    el.append(h('span', { className: 'in' }, el.want));
  };
  if (el.timer) return;
  const rest = 260 - (Date.now() - (el.since || 0));
  if (rest > 0) el.timer = setTimeout(go, rest); else go();
}

// Follow keeps the end of a conversation in view, until the user scrolls up.
// pill is the way back, which tells how much is new.
export class Follow {
  constructor(sc, inner, draw) {
    Object.assign(this, { sc, draw, on: true, fresh: 0 });
    let last = 0;
    sc.addEventListener('wheel', (e) => { if (e.deltaY < 0) this.off(); }, { passive: true });
    sc.addEventListener('touchmove', () => this.off(true), { passive: true });
    sc.addEventListener('keydown', (e) => { if (['PageUp', 'Home', 'ArrowUp'].includes(e.key) && !e.target.closest('input, textarea, .xterm')) this.off(); });
    sc.addEventListener('pointerdown', (e) => { if (e.target === sc) this.off(true); }); // the scroll bar
    sc.addEventListener('scroll', () => {
      if (!this.on && this.far() <= 4 && sc.scrollTop > last) this.back();
      last = sc.scrollTop;
      this.paint();
    });
    const watch = new ResizeObserver(() => this.kick());
    watch.observe(inner);
    watch.observe(sc);
    this.pill = h('button', { type: 'button', className: 'latest off', onclick: () => { this.back(); this.kick(); } });
    sc.after(this.pill);
  }
  far() { return this.sc.scrollHeight - this.sc.clientHeight - this.sc.scrollTop; }
  back() { this.on = true; this.fresh = 0; this.paint(); }
  off(soft) { if (this.sc.scrollHeight - this.sc.clientHeight > 4 && !(soft && this.far() <= 4)) this.on = false; this.paint(); }
  news(n) { if (!this.on && n) { this.fresh += n; this.paint(); } }
  jump() { if (this.on) this.sc.scrollTop = 1e7; }
  kick() {
    if (!this.on) return this.paint();
    if (this.moving) return;
    const step = () => {
      this.moving = 0;
      const d = this.far();
      if (!this.on || d < 1 || !this.sc.clientHeight) return this.paint();
      this.sc.scrollTop += calm() || d > 1500 ? d : Math.max(1, d * 0.24);
      this.moving = requestAnimationFrame(step);
    };
    this.moving = requestAnimationFrame(step);
  }
  paint() {
    const far = !this.on && this.far() > 48;
    this.pill.classList.toggle('off', !far);
    this.pill.tabIndex = far ? 0 : -1;
    if (far) paint(this.pill, this.draw(this.fresh));
  }
}

// Ghost shows in grey what may come next in a text field. Tab takes it over,
// to be changed or sent. It never sends anything.
// offer gives a whole message, for an empty field; words finishes what is being
// written.
export class Ghost {
  constructor(text, words) {
    Object.assign(this, { text, words, whole: '', now: '' });
    this.before = h('span', { className: 'pre' });
    this.rest = h('span', { className: 'gt' });
    this.el = h('div', { className: 'ghost1', 'aria-hidden': 'true' }, this.before, this.rest, h('kbd', {}, 'Tab'));
    text.addEventListener('input', () => this.look());
    text.addEventListener('click', () => this.look());
    text.addEventListener('compositionstart', () => { this.composing = true; this.show(''); });
    text.addEventListener('compositionend', () => { this.composing = false; this.look(); });
    text.addEventListener('blur', () => { if (text.value) this.show(''); });
    text.addEventListener('keydown', (e) => {
      if (!this.now || e.isComposing) return;
      if (e.key === 'Tab' && !e.shiftKey && !e.ctrlKey && !e.altKey && !e.metaKey) {
        e.preventDefault();
        text.value += this.now;
        this.whole = '';
        text.setSelectionRange(text.value.length, text.value.length);
        text.dispatchEvent(new Event('input'));
        this.show('');
      } else if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        this.whole = '';
        this.show('');
      }
    });
  }
  offer(s) {
    if (s === this.offered) return;
    this.offered = s;
    this.whole = s || '';
    this.look();
  }
  place(s) { this.hint = s; this.text.placeholder = this.now && !this.text.value ? '' : s; }
  show(s) {
    this.now = s;
    this.el.classList.toggle('on', !!s);
    this.before.textContent = this.text.value;
    this.rest.textContent = s;
    this.text.placeholder = s && !this.text.value ? '' : this.hint || '';
  }
  look() {
    const { text } = this, v = text.value;
    if (this.composing || text.disabled || text.selectionStart !== v.length || v.includes('\n')) return this.show('');
    if (this.whole && this.whole !== v && this.whole.startsWith(v)) return this.show(this.whole.slice(v.length));
    if (v) this.whole = '';
    if (v.trim().length < 2) return this.show('');
    const words = this.words();
    const line = words.find((w) => w.length > v.length && w.startsWith(v));
    if (line) return this.show(line.slice(v.length));
    // The longest end of the text with which a word begins.
    const end = v.match(/[\w./@-]{2,}$|[\u3400-\u9fff]{2,}$/)?.[0] || '';
    for (let n = Math.min(end.length, 16); n >= 2; n--) {
      const w = words.find((x) => x.length > n && x.length < 60 && x.startsWith(end.slice(-n)));
      if (w) return this.show(w.slice(n));
    }
    this.show('');
  }
}
