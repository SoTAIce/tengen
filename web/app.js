import { Terminal } from './vendor/xterm.mjs';
import { FitAddon } from './vendor/addon-fit.mjs';
import markdown from './markdown.js';

// ---------- small helpers ----------

let lang = localStorage.lang || (navigator.language.startsWith('zh') ? 'zh' : 'en');
const t = (zh, en) => (lang === 'zh' ? zh : en);
const isMac = /Mac|iPhone|iPad/.test(navigator.platform);

const css = (name) => getComputedStyle(document.documentElement).getPropertyValue(name).trim();

// h builds DOM nodes. Text always goes through text nodes, never through HTML.
function h(tag, props = {}, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k in el && k !== 'list') el[k] = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  el.append(...kids.flat(Infinity).filter((k) => k != null && k !== false));
  return el;
}

// paint replaces the children of el only when they differ. State arrives up to
// ten times a second, and rebuilding equal buttons would lose focus and clicks.
function paint(el, ...kids) {
  const next = h('div', {}, kids);
  if (next.innerHTML === el.innerHTML) return;
  const stops = () => [...el.querySelectorAll('button, input, select')];
  const at = el.contains(document.activeElement) ? stops().indexOf(document.activeElement) : -1;
  el.replaceChildren(...next.childNodes);
  if (at >= 0) stops()[at]?.focus({ preventScroll: true });
}
const svg = (body, cls = '') => { const el = h('span', { className: 'icon' + (cls && ' ' + cls), 'aria-hidden': 'true' }); el.innerHTML = `<svg viewBox="0 0 16 16">${body}</svg>`; return el; }; // only fixed drawings from below
const DRAWINGS = {
  side: '<rect x="2" y="3" width="12" height="10" rx="1.5"/><path d="M6 3v10"/>',
  plus: '<path d="M8 3.5v9M3.5 8h9"/>',
  list: '<path d="M3 4.5h10M3 8h10M3 11.5h6"/>',
  find: '<circle cx="7" cy="7" r="4"/><path d="m10 10 3 3"/>',
  file: '<path d="M4 2.5h5l3 3v8H4zM9 2.5v3h3"/>',
  down: '<path d="M8 2.5V10M5 7l3 3 3-3M3 13.5h10"/>',
  send: '<path d="M8 13V3.5M4 7l4-3.5L12 7"/>',
  stop: '<rect x="5" y="5" width="6" height="6" rx="1" fill="currentColor"/>',
  big: '<path d="M9.5 3H13v3.5M6.5 13H3V9.5M13 3 9 7M3 13l4-4"/>',
  small: '<path d="M13 6.5H9.5V3M3 9.5h3.5V13M9.5 6.5 13 3M6.5 9.5 3 13"/>',
  x: '<path d="m4 4 8 8M12 4l-8 8"/>',
  chev: '<path d="m6 4 4 4-4 4"/>',
  pick: '<path d="m4.500 6.500 3.500 3.500 3.500-3.500"/>',
  fold: '<path d="M2 4h4l1.500 1.500H14v7H2z"/>',
  chat: '<path d="M2.500 3.500h11v7.500H7l-3 2.500V11H2.500z"/>',
  term: '<path d="m3.500 5 3 3-3 3M8 11.500h4.500"/>',
  more: '<path d="M3.500 8h.01M8 8h.01M12.500 8h.01" stroke-width="2.200"/>',
  trash: '<path d="M3 4.500h10M6.500 4.500v-2h3v2M4.500 4.500l.5 9h6l.5-9"/>',
  again: '<path d="M12.800 6.500A5 5 0 0 0 3.600 6M3.200 9.500a5 5 0 0 0 9.200.500M3.500 3.300V6.200h2.900M12.500 12.700V9.800H9.600"/>',
  gauge: '<path d="M3 11.500a5.500 5.500 0 1 1 10 0M8 10l2.300-3.300"/>',
  plan: '<rect x="3" y="2.500" width="10" height="11" rx="1.500"/><path d="M5.500 6l1 1 1.500-1.700M9.700 6.300h1M5.500 10l1 1 1.500-1.700M9.700 10.300h1"/>',
  flow: '<path d="M3 4h5M5.500 8h7M8.500 12h4.500"/>',
  tools: '<path d="M9.800 3.200a3 3 0 0 0-3.700 3.900L2.800 10.400a1.300 1.300 0 0 0 0 1.900l.900.900a1.300 1.300 0 0 0 1.900 0l3.300-3.300a3 3 0 0 0 3.900-3.700L11 8 8.900 7.100 8 5z"/>',
  one: '<circle cx="8" cy="8" r="3"/>',
  many: '<rect x="2.500" y="3.500" width="4.500" height="9" rx="1"/><rect x="9" y="3.500" width="4.500" height="9" rx="1"/>',
  team: '<circle cx="8" cy="4" r="1.700"/><circle cx="3.700" cy="12" r="1.700"/><circle cx="12.300" cy="12" r="1.700"/><path d="M8 5.700v2.500M3.700 10.300V8.200h8.600v2.100"/>',
  gear: '<path d="M2.500 5h6M11.500 5h2M2.500 11h2M7.500 11h6"/><circle cx="10" cy="5" r="1.500"/><circle cx="6" cy="11" r="1.500"/>',
  copy: '<rect x="5.500" y="5.500" width="8" height="8" rx="1.500"/><path d="M10.500 5.500v-3h-8v8h3"/>',
  winmin: '<path d="M4 8.500h8"/>',
  winmax: '<rect x="4" y="4" width="8" height="8" rx="1"/>',
  winr: '<path d="M6 6V4.500A.500.500 0 0 1 6.500 4H11.500a.500.500 0 0 1 .500.500V9.500a.500.500 0 0 1-.500.500H10"/><rect x="4" y="6" width="6" height="6" rx=".800"/>',
  winclose: '<path d="m4.500 4.500 7 7M11.500 4.500l-7 7"/>',
  edit: '<path d="M3 13l.700-2.800L10.500 3.400a1.200 1.200 0 0 1 1.700 0l.400.400a1.200 1.200 0 0 1 0 1.700L5.800 12.300z"/>',
  pin: '<path d="M6 2.500h4L9.500 6.500l2 2.500h-7l2-2.500zM8 9v4.500"/>',
  box: '<path d="M2.500 3.500h11v3h-11zM3.500 6.500v6h9v-6M6.500 9h3"/>',
  sun: '<circle cx="8" cy="8" r="5.500"/><path d="M8 2.500v11a5.500 5.500 0 0 0 0-11z" fill="currentColor"/>',
  // states
  working: '<path d="M8 2.500A5.500 5.500 0 1 1 2.500 8"/>',
  blocked: '<circle cx="8" cy="8" r="5.500"/><circle cx="8" cy="8" r="2" fill="currentColor"/>',
  error: '<circle cx="8" cy="8" r="5.500"/><path d="m6 6 4 4m0-4-4 4"/>',
  done: '<circle cx="8" cy="8" r="5.500"/><path d="m5.500 8.200 1.700 1.700 3.300-3.500"/>',
  kept: '<path d="m4 8.500 2.700 2.500L12 5.500"/>',
  idle: '<circle cx="8" cy="8" r="5.500"/>',
  stopped: '<circle cx="8" cy="8" r="5.500"/><path d="M6.500 6v4m3-4v4"/>',
};
const icon = (name, cls) => svg(DRAWINGS[name], cls);
// The marks of the agents are characters of Microsoft's Codicons.
const AGENTS = { claude: 0xec82, codex: 0xec81, antigravity: 0xec10, gemini: 0xec10 };
const agentIcon = (id, s) => (AGENTS[id] ? h('span', { className: `icon who ${id} ${s || ''}`, 'aria-hidden': 'true' }, String.fromCodePoint(AGENTS[id])) : icon('term', 'who ' + (s || '')));
const button = (name, label, onclick, extra = {}) => h('button', { type: 'button', className: 'ib', title: label, 'aria-label': label, onclick, ...extra }, icon(name));

const THEMES = { system: 'light dark', light: 'light', dark: 'dark' };
function applyTheme() {
  document.documentElement.style.colorScheme = THEMES[localStorage.theme] || THEMES.system;
  // Colours the title bar of the app window.
  document.querySelector('meta[name=theme-color]').content = getComputedStyle(top_).backgroundColor;
}

const toasts = h('div', { id: 'toasts', role: 'status' });
document.body.append(toasts);
const termLook = () => ({ background: css('--term'), foreground: css('--term-text'), cursor: css('--term-text'), selectionBackground: '#4a4a4a' });

function toast(text, bad, action) {
  const el = h('div', { className: 'toast' + (bad ? ' bad' : '') }, text, action ? h('button', { type: 'button', onclick: () => { el.remove(); action[1](); } }, action[0]) : '');
  // A modal dialog covers the page, so messages have to go inside it.
  (document.querySelector('dialog[open]') || document.body).append(toasts);
  toasts.append(el);
  setTimeout(() => el.remove(), bad ? 9000 : action ? 8000 : 4000);
}
// ---------- talking to the daemon ----------

const fromHash = new URLSearchParams(location.hash.slice(1)).get('token');
if (fromHash) {
  localStorage.token = fromHash;
  history.replaceState(null, '', location.pathname);
}

async function api(method, path, body) {
  const res = await fetch('/api' + path, {
    method,
    headers: { Authorization: 'Bearer ' + (localStorage.token || '') },
    body: method === 'POST' || method === 'PATCH' ? JSON.stringify(body || {}) : undefined,
  });
  const out = await res.json().catch(() => ({}));
  if (!res.ok) throw Object.assign(new Error(out.error || res.statusText), { status: res.status });
  return out;
}

// act runs a request behind a button: no double clicks, errors become toasts.
async function act(button, work, doneText) {
  if (button) button.disabled = true;
  try {
    const out = await work();
    if (doneText) toast(doneText);
    return out ?? true;
  } catch (e) {
    toast(e.message, true);
    return null;
  } finally {
    if (button) button.disabled = false;
  }
}

function socket(path) {
  const ws = new WebSocket(location.origin.replace(/^http/, 'ws') + '/api' + path, ['narwhal', 'auth.' + localStorage.token]);
  ws.binaryType = 'arraybuffer';
  return ws;
}
// ---------- state ----------

let state = null;
let online = false;
let retry = 500;

// What the window shows. A task is one conversation, several side by side, or a
// lead with its helpers. face is how conversations are shown; panel is what is
// open next to a single one: the agent's own
// command line, its files, or how a team works together (flow).
const view = {
  page: 'home', task: null, sel: null, solo: null, face: 'chat', // of conversations side by side
  panel: innerWidth < 1000 ? '' : localStorage.panel ?? 'cli', crewPanel: innerWidth < 1000 ? '' : localStorage.crewPanel ?? 'flow', wide: false, inner: 'chat', // next to a single one
};

function connect() {
  const ws = socket('/events');
  ws.onmessage = (e) => {
    const before = state;
    state = JSON.parse(e.data);
    online = true;
    retry = 500;
    announce(before);
    render();
  };
  ws.onclose = async () => {
    online = false;
    try {
      await api('GET', '/state');
    } catch (e) {
      if (e.status === 401) return showLogin();
    }
    render();
    setTimeout(connect, retry);
    retry = Math.min(retry * 2, 8000);
  };
}

const READABLE = ['claude', 'codex', 'antigravity', 'gemini']; // the daemon can read their final answers; the last is history
// Workspaces made together, one per agent, are one task.
const taskIdOf = (w) => w.taskId || w.id;
function tasks() {
  const all = new Map();
  for (const w of state.workspaces) {
    if (w.main && !termsOf(w.id).length) continue;
    const id = taskIdOf(w);
    if (!all.has(id)) all.set(id, { id, name: w.main ? (repoOf(w)?.folder ? t('原文件夹', 'Original folder') : t('主仓库', 'Main checkout')) : w.name, repo: state.repos.find((r) => r.id === w.repoId), list: [], copies: [], at: w.createdAt });
    // The copies of helpers belong to the result of their lead.
    if (!w.parent) all.get(id).list.push(w);
    else all.get(id).copies.push(w);
  }
  return [...all.values()];
}
const taskOf = (id) => tasks().find((x) => x.id === id);
// What a helper made or failed at is for its lead; only its work and its questions count here.
const taskTerms = (task) => [...task.list, ...task.copies].flatMap((w) => termsOf(w.id)).filter((x) => !x.parent || ['blocked', 'working'].includes(look(x)));
const wsOf = (id) => state.workspaces.find((w) => w.id === id);
const termsOf = (id) => state.terminals.filter((x) => x.workspaceId === id);
// Agents called by another agent of the same workspace, since its conversation began.
// Agents called by another agent, since its conversation began.
// crewOf lists everyone below a lead, also the helpers of helpers, with how deep they are.
const crewOf = (x, depth = 0) => helpersOf(x).flatMap((y) => [{ y, depth }, ...crewOf(y, depth + 1)]);
const helpersOf = (x) => state.terminals.filter((y) => y.parent === x.id && ms(y.createdAt) >= ms(x.createdAt));
// Whoever leads the conversation of a workspace now: the last one that joined.
const leadOf = (id) => { const l = termsOf(id); return l.findLast((y) => y.agent !== 'shell' && !y.parent) || l.find((y) => !y.parent); };
const repoOf = (w) => state.repos.find((r) => r.id === w.repoId);
// Where an applied result goes: a branch, or the folder itself.
const goal = (w) => (repoOf(w)?.folder ? t('原文件夹', 'the folder') : w.base);
const agentName = (id) => (id === 'shell' ? t('终端', 'Shell') : id === 'gemini' ? 'Gemini CLI' : state.agents.find((a) => a.id === id)?.name || id);
// A delegated agent is stopped once it has answered.
const look = (x) => (x.running || x.exitCode != null ? x.status.state : x.answer ? 'done' : 'stopped');
const rank = { blocked: 5, error: 4, working: 3, done: 2, idle: 1, stopped: 0 };
const overall = (list) => list.map(look).sort((a, b) => rank[b] - rank[a])[0] || 'stopped';
const mark = (s, label) => { const el = icon(s, 's ' + s); if (label) { el.removeAttribute('aria-hidden'); el.setAttribute('role', 'img'); el.setAttribute('aria-label', label); el.title = label; } return el; };
// Times come with different offsets, so they are compared as numbers only.
const ms = (iso) => (iso ? new Date(iso).getTime() : 0);
const clock = (iso) => new Date(iso).toLocaleTimeString(lang === 'zh' ? 'zh-CN' : 'en-US', { hour: '2-digit', minute: '2-digit', hour12: false });

function stateText(x) {
  const s = look(x);
  if (s === 'blocked') {
    return { permission: t('等你批准', 'Needs approval'), question: t('有问题问你', 'Has a question'), auth: t('需要登录', 'Needs sign-in'), plan: t('等你确认分工', 'Has a plan for you'), setup: t('需要登录或确认', 'Needs sign-in or a confirmation') }[x.status.kind] || t('需要你', 'Needs you');
  }
  return {
    working: t('工作中', 'Working'), done: t('已完成', 'Done'), error: t('出错', 'Error'),
    idle: t('空闲', 'Idle'), stopped: t('已停止', 'Stopped'),
  }[s];
}
const began = (x) => (ms(x.startedAt) > ms(x.createdAt) ? x.startedAt : x.createdAt);
function span(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return t(`${s} 秒`, `${s}s`);
  const m = Math.floor(s / 60);
  return m < 60 ? t(`${m} 分 ${s % 60} 秒`, `${m}m ${s % 60}s`) : t(`${Math.floor(m / 60)} 小时 ${m % 60} 分`, `${Math.floor(m / 60)}h ${m % 60}m`);
}
const timer = (iso) => h('time', { 'data-since': iso }, span(Date.now() - new Date(iso)));
setInterval(() => { for (const el of document.querySelectorAll('[data-since]')) el.textContent = span(Date.now() - new Date(el.dataset.since)); }, 1000);
function when(iso) {
  const d = new Date(iso), days = Math.floor((new Date().setHours(0, 0, 0, 0) - new Date(d).setHours(0, 0, 0, 0)) / 864e5);
  return days < 1 ? clock(iso) : days === 1 ? t('昨天', 'Yesterday') : d.toLocaleDateString(lang === 'zh' ? 'zh-CN' : 'en-US', { month: 'short', day: 'numeric' });
}
const canPlan = (id) => !!state.agents.find((a) => a.id === id)?.canPlan;
const modelLabel = (agent, model) => state.agents.find((a) => a.id === agent)?.models?.find((m) => m.id === model)?.name || model;
const modelName = (agent, model) => agentName(agent) + ' · ' + (modelLabel(agent, model) || t('默认型号', 'default model'));

function announce(before) {
  const unread = state.terminals.filter((x) => x.unread);
  document.title = (unread.length ? `(${unread.length}) ` : '') + 'Narwhal';
  if (!before || !('Notification' in window) || Notification.permission !== 'granted') return;
  const old = new Map(before.terminals.map((x) => [x.id, x]));
  for (const x of unread) {
    const was = old.get(x.id);
    if ((was?.unread && was.status.state === x.status.state) || isVisible(x.id)) continue;
    const w = wsOf(x.workspaceId);
    const n = new Notification(`${stateText(x)} · ${w?.name || ''}`, { body: x.status.msg || x.answer || agentName(x.agent), tag: x.id });
    n.onclick = () => { window.focus(); openTask(taskIdOf(w)); };
  }
}
const isVisible = (id) => document.hasFocus() && view.page === 'task' && members().some((m) => m.x && shown(m) && (m.x.id === id || view.crewPanel === 'flow' && crewOf(m.x).some((c) => c.y.id === id)));

function go(page, task) {
  Object.assign(view, { page, task: task || null, sel: null, solo: null });
  if (page === 'new') setTimeout(() => start.box.focus());
  shell.classList.remove('nav');
  render();
}
const openTask = (id) => go('task', id);
const panelKey = () => (crewed(task_()) ? 'crewPanel' : 'panel');
function setPanel(id) {
  const key = panelKey();
  view[key] = id;
  view.wide = !!id && view.wide;
  if (innerWidth >= 1000) localStorage[key] = id;
  render();
}
function openHelper(id, inner = 'chat') { Object.assign(view, { sel: id, inner }); setPanel('flow'); }

// ---------- terminals ----------

const panes = new Map();

function markSeen(id) {
  const x = state?.terminals.find((y) => y.id === id);
  if (!x?.unread) return;
  x.unread = false; // the next state confirms it
  api('POST', `/terminals/${id}/seen`).catch(() => {});
}

class Pane {
  constructor(id) {
    this.id = id;
    const bytes = new TextEncoder();
    this.screen = h('div', { className: 'screen' });
    this.cap = h('div', { className: 'cap' });
    this.bar = h('div', { className: 'bar', hidden: true });
    const input = h('input', { placeholder: t('给它发消息', 'Message the agent'), 'aria-label': t('消息', 'Message') });
    const form = h('form', {
      className: 'composer',
      onsubmit: async (e) => {
        e.preventDefault();
        if (input.value.trim() && await act(e.submitter, () => api('POST', `/terminals/${id}/send`, { text: input.value }))) input.value = '';
      },
    }, input, h('button', { className: 'btn p' }, t('发送', 'Send')));
    const key = (label, name, code) => h('button', { type: 'button', 'aria-label': name, onclick: () => {
      this.sendBytes(bytes.encode(this.term.modes.applicationCursorKeysMode ? code.replace('[', 'O') : code));
      this.seen();
    } }, label);
    this.keys = h('div', { className: 'keys' }, key('↑', t('上', 'Up'), '\x1b[A'), key('↓', t('下', 'Down'), '\x1b[B'),
      key(t('回车', 'Enter'), t('回车', 'Enter'), '\r'), key('Esc', 'Esc', '\x1b'));
    this.el = h('div', { className: 'pane' }, this.cap, this.screen, this.bar, this.keys, form);
    this.term = new Terminal({
      fontFamily: css('--mono'),
      fontSize: 13, scrollback: 10000, cursorBlink: true, macOptionIsMeta: true,
      theme: termLook(),
      linkHandler: { activate: (_e, uri) => { if (/^https?:/i.test(uri)) window.open(uri, '_blank', 'noopener,noreferrer'); } },
    });
    this.fit = new FitAddon();
    this.term.loadAddon(this.fit);
    this.term.attachCustomKeyEventHandler((e) => !isQuickKey(e));
    this.quiet = true; // while a replay is parsed, xterm answers old queries: drop those
    this.term.onData((d) => { if (!this.quiet) this.sendBytes(bytes.encode(d)); });
    this.term.onBinary((d) => { if (!this.quiet) this.sendBytes(Uint8Array.from(d, (c) => c.charCodeAt(0))); });
    this.term.onResize(() => this.tell('resize'));
    this.screen.addEventListener('focusin', () => { this.tell('focus'); this.seen(); });
    new ResizeObserver(() => this.refit()).observe(this.screen);
    this.live = false;
  }

  sendBytes(p) { if (this.ws?.readyState === 1) this.ws.send(p); }
  tell(type) {
    if (this.ws?.readyState === 1) this.ws.send(JSON.stringify({ type, cols: this.term.cols, rows: this.term.rows }));
  }
  refit() {
    if (this.screen.offsetWidth < 40 || this.screen.offsetHeight < 20) return;
    if (!this.opened) { this.term.open(this.screen); this.opened = true; }
    this.fit.fit();
    if (this.wantFocus) { this.wantFocus = false; this.term.focus(); }
  }
  focus() {
    if (this.opened && this.screen.offsetWidth) this.term.focus();
    else this.wantFocus = true;
  }
  seen() { markSeen(this.id); }

  connect() {
    if (this.live || !this.opened) return;
    this.live = true;
    const ws = this.ws = socket(`/terminals/${this.id}/ws`);
    let replayed = false;
    ws.onmessage = (e) => {
      if (typeof e.data === 'string') {
        const m = JSON.parse(e.data);
        if (m.type === 'replay') {
          this.quiet = true;
          this.term.reset();
          this.term.resize(m.cols, m.rows); // history has to wrap at the width it was written for
        }
        return;
      }
      const data = new Uint8Array(e.data);
      if (replayed) return this.term.write(data);
      replayed = true;
      this.term.write(data, () => {
        this.quiet = false;
        this.refit();
        this.tell('focus');
      });
    };
    ws.onclose = () => {
      this.quiet = true;
      setTimeout(() => { this.live = false; syncPanes(); }, 800);
    };
  }

  update(x) {
    paint(this.cap, `${agentName(x.agent)} · ${stateText(x)}`);
    this.bar.hidden = x.running || !!x.login;
    if (!x.running && !x.login) {
      const canResume = x.sessionId && (x.answer || !READABLE.includes(x.agent)) && state.agents.find((a) => a.id === x.agent)?.canResume;
      const restart = (resume) => (e) => act(e.currentTarget, () => api('POST', `/terminals/${x.id}/restart`, { resume }));
      const label = x.parent && x.answer ? t('它已交回结果。', 'It has handed in its result.') : x.exitCode == null ? t('Narwhal 重启后，这个终端已停止。', 'This terminal stopped when Narwhal restarted.')
        : t(`进程已退出（代码 ${x.exitCode}）。`, `The process exited (code ${x.exitCode}).`);
      paint(this.bar, h('span', { className: 'g1' }, label),
        canResume ? h('button', { className: 'btn p', onclick: restart(true) }, t('继续对话', 'Resume conversation')) : '',
        h('button', { className: 'btn', onclick: restart(false) }, t('重新开始', 'Start over')));
    }
    if (this.wasRunning === false && x.running) this.live = false;
    this.wasRunning = x.running;
    if (x.running || x.exitCode != null) this.connectSoon(x);
    if (isVisible(this.id)) this.seen();
  }
  connectSoon(x) {
    if (this.live) return;
    // An exited terminal is replayed once; there is nothing more to wait for.
    if (!x.running && this.replayedExit) return;
    this.refit();
    if (!this.opened) return;
    this.replayedExit = !x.running;
    this.connect();
  }
  dispose() { this.live = true; this.ws?.close(); this.term.dispose(); this.el.remove(); }
}
// A terminal is shown in one place at a time. Whoever wants to show one says so
// while the page is drawn.
const places = new Map();
// Signing in happens in a terminal that belongs to no conversation.
const termById = (id) => state.terminals.find((x) => x.id === id) || (state.accounts || []).filter((a) => a.login?.terminal === id).map((a) => ({ id, agent: a.agent, running: a.login.running, exitCode: a.login.exitCode, status: {}, login: true }))[0];
function syncPanes() {
  for (const [id, p] of panes) if (!termById(id)) { p.dispose(); panes.delete(id); }
  for (const [id, host] of places) {
    if (!panes.has(id)) panes.set(id, new Pane(id));
    if (panes.get(id).el.parentNode !== host) host.append(panes.get(id).el);
  }
  for (const [id, p] of panes) p.el.hidden = !places.has(id);
  for (const id of places.keys()) if (termById(id)) panes.get(id).update(termById(id));
}

// ---------- files ----------

const removing = new Set(); // workspaces being deleted, whose agents stop first

async function fetchFile(ws, path) {
  const res = await fetch(`/api/workspaces/${ws}/file?path=${encodeURIComponent(path)}`, { headers: { Authorization: 'Bearer ' + localStorage.token } });
  if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error || res.statusText);
  return res.blob();
}

function save(blob, name) {
  const url = URL.createObjectURL(blob);
  h('a', { href: url, download: name }).click();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
}

const IMAGES = { png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp', svg: 'image/svg+xml' };
// fileBody shows a file. release frees it again.
async function fileBody(ws, path) {
  const name = path.split('/').pop();
  const ext = name.includes('.') ? name.split('.').pop().toLowerCase() : '';
  const blob = await fetchFile(ws, path);
  let url, body;
  if (IMAGES[ext]) {
    url = URL.createObjectURL(new Blob([blob], { type: IMAGES[ext] }));
    body = h('img', { src: url, alt: name });
  } else if (ext === 'html' || ext === 'htm') {
    // The empty sandbox gives the page no scripts and no access to this one.
    url = URL.createObjectURL(new Blob([blob], { type: 'text/html;charset=utf-8' }));
    body = h('iframe', { sandbox: '', src: url, title: name });
  } else {
    const text = blob.size > 1 << 20 ? null : await blob.text();
    if (text == null || text.includes('\0')) body = h('p', { className: 'dim' }, t('这个文件不能在这里预览，请下载后打开。', 'This file has no preview here. Download it to open it.'));
    else body = ext === 'md' || ext === 'markdown' ? markdown(text, h) : h('pre', { className: 'text' }, text);
  }
  return { name, blob, body, release: () => url && URL.revokeObjectURL(url) };
}

const fileList = (ws, files, onpick) => h('ul', { className: 'fl' }, files.map((f) => h('li', {},
  h('button', { type: 'button', disabled: f.status === 'deleted', title: f.path, onclick: () => onpick(f.path) }, icon('file'), h('span', { className: 'g1 el' }, f.path), h('span', { className: 'dim' }, FILE_STATES()[f.status])),
  f.status === 'deleted' ? '' : button('down', t(`下载 ${f.path}`, `Download ${f.path}`), (e) => act(e.currentTarget, async () => save(await fetchFile(ws, f.path), f.path.split('/').pop()))))));
const FILE_STATES = () => ({ added: t('新增', 'new'), deleted: t('已删除', 'deleted'), renamed: t('改名', 'renamed'), modified: t('修改', 'changed') });

// Preview shows the files an agent made, one at a time.
class Preview {
  constructor(ws) {
    this.ws = ws;
    this.bar = h('div', { className: 'fb', role: 'tablist' });
    this.body = h('div', { className: 'bd pvw' });
    this.el = h('div', { className: 'face' }, this.bar, this.body);
  }
  show(files) {
    const list = files.filter((f) => f.status !== 'deleted');
    if (!list.some((f) => f.path === this.path)) this.path = (list.find((f) => /\.(html?|md)$/i.test(f.path)) || list[0])?.path;
    paint(this.bar, list.map((f) => h('button', { type: 'button', className: 'f', role: 'tab', 'aria-selected': String(f.path === this.path), title: f.path, onclick: () => { this.path = f.path; render(); } }, f.path.split('/').pop())), h('span', { className: 'g1' }),
      this.path ? button('down', t('下载', 'Download'), (e) => act(e.currentTarget, async () => save(await fetchFile(this.ws, this.path), this.path.split('/').pop()))) : '');
    const key = JSON.stringify([this.path, files.stamp]);
    if (key === this.key) return;
    this.key = key;
    if (!this.path) return this.body.replaceChildren(h('p', { className: 'nil' }, t('还没有文件。', 'No files yet.')));
    fileBody(this.ws, this.path).then((f) => {
      if (key !== this.key) return f.release();
      this.release?.();
      this.release = f.release;
      this.body.replaceChildren(h('div', { className: 'paper' }, f.body));
    }, (e) => { if (key === this.key) this.body.replaceChildren(h('p', { className: 'nil' }, e.message)); });
  }
}

// ---------- choosing a model ----------

const order = (a) => READABLE.indexOf(a.id) + 1 || 9;
const usable = () => state.agents.filter((a) => a.installed || a.canInstall).sort((a, b) => order(a) - order(b));

// pickModel opens a menu above or below a button. Any name can be typed, since
// new models appear faster than any list.
function pickModel(anchor, now, agents, onpick) {
  const input = h('input', { type: 'text', placeholder: t('查找，或输入型号名', 'Find, or type a model name'), 'aria-label': t('型号', 'Model'), autocomplete: 'off' });
  const list = h('div', { className: 'opts', role: 'listbox' });
  let items = [], at = 0;
  const choose = (o) => { menu.hidePopover(); onpick(o.agent, o.model); };
  const draw = () => {
    items.forEach((o, i) => o.el.setAttribute('aria-selected', String(i === at)));
    items[at]?.el.scrollIntoView({ block: 'nearest' });
  };
  const fill = () => {
    const q = input.value.trim(), low = q.toLowerCase();
    const fresh = agents.map((a) => state.agents.find((b) => b.id === a.id) || a); // the list may have grown meanwhile
    items = [];
    const groups = fresh.map((a) => {
      const all = [{ id: '', name: t('默认型号', 'Default model') }, ...(a.models || [])];
      const hits = all.filter((m) => !q || `${a.name} ${m.name} ${m.id}`.toLowerCase().includes(low));
      if (/^[a-z0-9][\w.:/@[\]-]*$/i.test(q) && !all.some((m) => m.id === q)) hits.push({ id: q, name: t(`使用“${q}”`, `Use “${q}”`), typed: true });
      if (!hits.length) return '';
      return [h('div', { className: 'og' }, a.name, a.installed ? '' : h('span', { className: 'dim' }, t('首次使用时自动安装', 'installed on first use'))), hits.map((m) => {
        const o = { agent: a.id, model: m.id }, on = a.id === now.agent && m.id === (now.model || '');
        o.el = h('button', { type: 'button', role: 'option', title: m.id, onclick: () => choose(o) }, h('span', { className: 'g1 el' }, m.name), on ? icon('kept') : '');
        if (on) at = items.length;
        items.push(o);
        return o.el;
      })];
    });
    if (q) at = 0;
    list.replaceChildren(...groups.flat(3).filter(Boolean), ...(items.length ? [] : [h('p', { className: 'nil' }, t('没有找到。', 'Nothing found.'))]));
    draw();
  };
  input.oninput = fill;
  input.onkeydown = (e) => {
    if (e.isComposing) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); at = (at + (e.key === 'ArrowDown' ? 1 : items.length - 1)) % (items.length || 1); draw(); }
    if (e.key === 'Enter') { e.preventDefault(); if (items[at]) choose(items[at]); }
  };
  const menu = popup(anchor, 'models', input, list);
  // The CLIs are asked again what they offer, which can take some seconds.
  const known = () => JSON.stringify(state.agents.map((a) => a.models));
  let before = known();
  api('POST', '/models').catch(() => {});
  const watch = setInterval(() => { if (!menu.isConnected) clearInterval(watch); else if (known() !== before) { before = known(); fill(); } }, 500);
  fill();
  input.focus();
}

// popup shows a small menu next to a button; a click elsewhere closes it.
function popup(anchor, cls, ...kids) {
  const el = h('div', { className: 'menu ' + cls, popover: 'auto', ontoggle: (e) => { if (e.newState === 'closed') { el.remove(); if (anchor.isConnected) anchor.focus({ preventScroll: true }); } } }, kids);
  (anchor.closest('dialog') || document.body).append(el); // everything outside of an open dialog cannot be clicked
  el.showPopover();
  const a = anchor.getBoundingClientRect(), box = el.getBoundingClientRect();
  el.style.left = Math.max(8, Math.min(a.right - box.width, innerWidth - box.width - 8)) + 'px';
  if (a.top > innerHeight - a.bottom) el.style.bottom = innerHeight - a.top + 6 + 'px'; else el.style.top = a.bottom + 6 + 'px';
  el.style.maxHeight = Math.max(a.top, innerHeight - a.bottom) - 16 + 'px';
  return el;
}
const menuOf = (anchor, items) => {
  const el = popup(anchor, '', h('div', { className: 'opts' }, items.filter(Boolean).map(([name, label, run, cls]) => h('button', { type: 'button', className: cls || '', onclick: () => { el.hidePopover(); run(); } }, name ? icon(name) : '', h('span', { className: 'g1 el' }, label)))));
  return el;
};
const pill = (label, onclick, title) => h('button', { type: 'button', className: 'pill', title, onclick }, h('span', { className: 'el' }, label), icon('pick'));

// Box is where a message is written, with its tools below the text.
class Box {
  constructor(submit, rows) {
    this.submit = submit;
    this.text = h('textarea', { rows, oninput: () => { this.grow(); this.changed?.(); },
      // While an input method is composing, Enter picks a word.
      onkeydown: (e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && e.keyCode !== 229) { e.preventDefault(); this.el.requestSubmit(); } } });
    this.left = h('div', { className: 'tools g1' });
    this.right = h('div', { className: 'tools' });
    this.el = h('form', { className: 'box', onclick: (e) => { if (e.target === this.el) this.focus(); }, onsubmit: (e) => { e.preventDefault(); if (this.value) this.submit(); } }, this.text, h('div', { className: 'toolrow' }, this.left, this.right));
  }
  get value() { return this.text.value.trim(); }
  set value(v) { this.text.value = v; this.grow(); }
  grow() { this.text.style.height = 'auto'; if (this.text.value) this.text.style.height = Math.min(this.text.scrollHeight, 260) + 'px'; }
  focus() { this.text.focus({ preventScroll: true }); }
  tools(left, right) { paint(this.left, left); paint(this.right, right); }
}

// ---------- conversations ----------

const talks = new Map(); // by member key

// Talk is one conversation on the page. Those of agents that another agent
// called can be read but not written to.
class Talk {
  constructor(m) {
    this.ws = m.ws;
    this.child = m.child;
    this.head = h('header', { className: 'ph' });
    this.thread = h('div', { className: 'th' });
    this.scroll = h('div', { className: 'bd' }, this.thread);
    this.slot = h('div', { className: 'slot' });
    this.queue = h('div', { className: 'queue' });
    this.box = new Box(() => this.send(), 1);
    this.context = h('div', { className: 'ctx' });
    this.foot = h('div', { className: 'cp' }, this.queue, this.box.el, this.context);
    this.chat = h('div', { className: 'face chat' }, this.scroll, this.foot);
    this.strip = h('div', { className: 'fb', role: 'tablist' });
    this.host = h('div', { className: 'host' });
    this.preview = new Preview(this.ws);
    this.diff = new Diff(this.ws);
    this.flow = new Flow();
    this.panel = h('div', { className: 'panel' }, this.strip, this.flow.el, this.host, this.preview.el, this.diff.el);
    this.el = h('section', { className: 'talk' }, this.head, h('div', { className: 'split' }, this.chat, this.panel));
    this.turns = null; // null until the first load
    this.files = [];
    this.open = new Map(); // which parts the user has folded or unfolded
    this.sent = null; // a message the agent has not written down yet
  }

  async load() {
    if (this.loading || removing.has(this.ws) || removing.has(wsOf(this.ws)?.parent) || !wsOf(this.ws) || this.child && !state.terminals.some((x) => x.id === this.child)) return;
    this.loading = true;
    const who = this.child && state.terminals.find((x) => x.id === this.child);
    const [turns, diff] = await Promise.all([
      this.child ? api('GET', `/terminals/${this.child}/result`).then((l) => l.map((y) => ({ ...y, agent: who.agent, terminal: who.id })), () => this.turns) : api('GET', `/workspaces/${this.ws}/chat`).catch(() => this.turns),
      api('GET', `/workspaces/${this.ws}/diff`).catch(() => null),
    ]);
    this.loading = false;
    this.turns = turns;
    if (this.sent && turns?.length > this.sent.after) this.sent = null;
    if (diff) {
      const files = diff.files.map((f) => ({ path: f.path, status: f.status }));
      files.stamp = JSON.stringify(diff.files.map((f) => [f.path, f.status, f.added, f.removed])) + (diff.files.some((f) => f.binary) ? Date.now() : '');
      this.files = files;
      this.diff.set(diff);
    }
    render();
  }

  get choice() {
    const x = this.x;
    // Gemini CLI is no longer offered; its conversations go on with its successor.
    return this.picked || (x.agent === 'gemini' && !state.agents.some((a) => a.id === 'gemini') ? { agent: 'antigravity', model: '', plan: false } : { agent: x.agent, model: x.model || '', plan: !!x.planning });
  }

  async send() {
    const all = this.toAll && this.others().length ? [this, ...this.others()] : [this];
    const text = this.box.value;
    const ok = await act(null, () => Promise.all(all.map((talk) => talk.say(text))));
    if (ok) { this.box.value = ''; this.stick = true; render(); }
  }
  // changes tells whether c differs from how the agent works now.
  changes(c) { const x = this.x; return c.agent !== x.agent || c.model !== (x.model || '') || !!c.plan !== !!x.planning; }
  // approve lets the agent carry out its plan, with what is in the box as a remark.
  approve() {
    const note = this.box.value.trim();
    this.picked = { ...this.choice, plan: false };
    return this.say(t('同意这个计划，开始做。', 'I approve this plan. Go ahead.') + (note ? '\n\n' + note : '')).then(() => { this.box.value = ''; render(); });
  }
  async say(text) {
    const c = this.choice, x = this.x, queued = look(x) === 'working' && this.changes(c);
    await api('POST', `/workspaces/${this.ws}/chat`, { text, ...c });
    this.picked = null;
    if (!queued) this.sent = { text, after: this.turns?.length || 0 };
    this.stick = true;
    setTimeout(() => this.load(), 400);
  }
  others() { return members().filter((m) => m.ws !== this.ws).map((m) => talks.get(m.key)).filter(Boolean); }

  // track loads the conversation again when something has happened to it.
  track(x) {
    const s = x ? look(x) : 'stopped';
    const news = JSON.stringify([x?.id, s, x?.answer, wsOf(this.ws).accepted, x?.halted, x?.queued, x?.log?.length]);
    if (news === this.news) return;
    this.news = news;
    this.since = Date.now();
    this.load();
    // Files and transcripts can land a moment after the state changes.
    if (s !== 'working') { setTimeout(() => this.load(), 1300); setTimeout(render, 4200); }
  }

  // update draws the conversation. alone returns its state for the title bar of
  // the page instead of showing a bar of its own. face shows one side only.
  update(m, { alone, face }) {
    const w = wsOf(this.ws), x = this.x = m.x;
    const s = x ? look(x) : 'stopped', planning = x?.status.kind === 'plan', many = !!face;
    this.track(x);
    if (x?.unread && document.hasFocus()) markSeen(x.id);
    const readable = x && READABLE.includes(x.agent);
    // Side by side there is room for one view each; a single one has a panel.
    const wanted = view[panelKey()];
    const chat = readable && (many ? face === 'chat' : !(wanted && view.wide));
    const panel = many ? (face === 'chat' ? (readable ? '' : 'cli') : face) : wanted === 'flow' && !crewed(task_()) ? 'cli' : wanted || (readable ? '' : 'cli');
    this.chat.hidden = !chat;
    this.panel.hidden = !panel;
    this.flow.el.hidden = panel !== 'flow';
    this.host.hidden = panel !== 'cli';
    this.preview.el.hidden = panel !== 'prev';
    this.diff.el.hidden = panel !== 'diff';

    const applied = w.accepted && !this.files.length;
    const files = this.files.length && s !== 'working' && !w.main && !repoOf(w)?.scratch && !m.child && !w.parent;
    const doing = x ? h('span', { className: 'dim el g1' }, m.child || w.parent || alone ? agentName(x.agent) + ' ' : '', modelLabel(x.agent, x.model) || '', s === 'working' ? [' ', timer(ms(began(x)) > ms(this.turns?.at(-1)?.start) ? began(x) : this.turns.at(-1).start)] : '') : h('span', { className: 'g1' });
    const bits = [
      s === 'blocked' || s === 'error' ? h('span', { className: s === 'error' ? 'red' : 'amb' }, stateText(x)) : '',
      applied ? h('span', { className: 'dim' }, t('已采用', 'Applied')) : files ? h('button', { type: 'button', className: 'btn' + (many ? '' : ' p'), title: t(`把这些文件写进${goal(w)}`, `Writes these files into ${goal(w)}`), onclick: (e) => act(e.currentTarget, () => api('POST', `/workspaces/${w.id}/accept`), t(`已采用到${/^\w/.test(goal(w)) ? ' ' : ''}${goal(w)}`, `Applied to ${goal(w)}`)) }, t('采用', 'Apply')) : '',
      !this.child && (many || view.solo) ? button(view.solo ? 'small' : 'big', view.solo ? t('恢复并排', 'Side by side') : t('只看这个', 'Only this one'), () => { view.solo = view.solo ? null : m.key; render(); }) : ''];
    this.head.hidden = !!alone;
    if (!alone) paint(this.head, x ? mark(s, stateText(x)) : '', x ? agentIcon(x.agent) : '', h('b', { className: 'el' }, m.label), doing, bits);
    if (panel) this.drawPanel(w, x, panel, many, readable);
    if (chat) this.drawChat(w, x, s, planning, panel === 'cli');
    return [doing, ...bits];
  }

  drawPanel(w, x, panel, many, readable) {
    // An agent that handed over has ended; what it said is in the conversation.
    const list = this.child ? [x] : termsOf(w.id).filter((y) => y === x || y.agent === 'shell');
    const at = list.find((y) => y.id === this.tab) || x || list[0];
    this.cliShown = panel === 'cli' && at?.id;
    const crew = !many && crewed(task_());
    const pick = (id, term) => { if (term) this.tab = term; if (many) { view.face = id; render(); } else setPanel(id); if (term) panes.get(term)?.focus(); };
    this.strip.hidden = !!this.child;
    const tab = (on, onclick, label, close) => h('span', { className: 'tab' + (on ? ' on' : '') }, h('button', { type: 'button', className: 'f', role: 'tab', 'aria-selected': String(on), onclick }, label), close || '');
    paint(this.strip, crew ? tab(panel === 'flow', () => { view.sel = null; pick('flow'); }, [icon('flow'), t('流程', 'Flow')]) : '', list.map((y) => tab(panel === 'cli' && y === at, () => pick('cli', y.id), [agentIcon(y.agent), agentName(y.agent)],
      y.agent === 'shell' ? button('x', t('关闭终端', 'Close terminal'), (e) => act(e.currentTarget, () => api('DELETE', `/terminals/${y.id}`)), { 'data-id': y.id }) : '')),
    many ? '' : [tab(panel === 'prev', () => pick('prev'), t('预览', 'Preview')), tab(panel === 'diff', () => pick('diff'), [t('改动', 'Changes'), this.files.length ? h('span', { className: 'dim' }, this.files.length) : ''])],
    this.child ? '' : button('plus', t('再开一个命令行', 'Open another command line'), (e) => act(e.currentTarget, async () => pick('cli', (await api('POST', `/workspaces/${w.id}/terminals`, { agent: 'shell' })).id))),
    h('span', { className: 'g1' }),
    many || !readable ? '' : [button(view.wide ? 'small' : 'big', view.wide ? t('同时显示对话', 'Show the conversation too') : t('只看这一边', 'Only this side'), () => { view.wide = !view.wide; render(); }), button('x', t('收起', 'Close the panel'), () => setPanel(''))]);
    if (this.cliShown) places.set(at.id, this.host);
    if (panel === 'flow') this.flow.update(x, this);
    if (panel === 'prev') this.preview.show(this.files);
    if (panel === 'diff') this.diff.sync();
  }

  drawChat(w, x, s, planning, beside) {
    const helpers = crewOf(x).map((c) => c.y);
    const asking = helpers.find((y) => look(y) === 'blocked');
    const last = this.turns?.at(-1);
    const answered = !!last?.answer && !this.sent;
    // Without an answer the terminal shows why: a sign-in, a question or an error.
    const lost = !this.sent && !x.halted && this.turns != null && !answered && ['done', 'idle', 'error', 'stopped'].includes(s) && Date.now() - this.since > 4000;
    const menu = (s === 'blocked' && !planning ? x : asking)?.menu; // it can be answered with buttons
    let term = (s === 'blocked' && !planning || asking || lost) && !menu;
    // A menu can be read a moment after the agent has stopped. Until then the
    // command line would only flash up.
    if (!term) this.bare = 0;
    else if (!this.bare) { this.bare = Date.now(); setTimeout(render, 800); }
    if (term && Date.now() - this.bare < 750) term = false;
    // The terminal next to the conversation is not shown a second time.
    const there = beside && this.cliShown === (asking || x).id;
    if (term && !there) places.set((asking || x).id, this.slot);
    this.slot.hidden = !term || there;
    const key = JSON.stringify([this.turns, this.sent, s, x.status, x.halted, x.planning, x.plan, x.planState, asking?.id, menu?.id, lost, there, this.events(x), [...this.open], this.files.stamp, w.accepted, lang]);
    if (key !== this.key) {
      this.key = key;
      const near = this.scroll.scrollHeight - this.scroll.scrollTop - this.scroll.clientHeight < 80;
      const typing = this.thread.contains(document.activeElement) && document.activeElement;
      this.thread.replaceChildren(...this.build(w, x, s, planning, asking, lost, there), this.slot);
      if (typing?.isConnected) typing.focus({ preventScroll: true });
      if (near || this.stick || !this.drawn) this.scroll.scrollTop = 1e7;
      this.stick = false;
      this.drawn = this.turns != null;
    }
    // The box below.
    const closed = this.child || w.parent;
    this.foot.hidden = !!closed;
    if (closed) return;
    const repo = repoOf(w), out = helpers.filter((y) => look(y) === 'working').length;
    paint(this.context, icon(repo?.scratch ? 'chat' : 'fold'), h('span', { className: 'el' }, repo?.scratch ? t('没有文件夹', 'No folder') : w.main ? repo?.name : t(`${repo?.name} 的副本`, `A copy of ${repo?.name}`)), h('span', { className: 'g1' }),
      out && view.crewPanel !== 'flow' ? h('button', { type: 'button', onclick: () => setPanel('flow') }, icon('flow'), t(`${out} 个帮手在工作`, `${out} helper(s) at work`)) : '');
    const stuck = s === 'blocked' || !this.turns?.length && !x.running;
    this.box.text.disabled = stuck;
    this.box.text.placeholder = s === 'blocked' ? (planning ? t('先确认上面的分工', 'Decide on the plan above first') : there && !menu ? t('先回答右边的提示', 'Answer on the right first') : t('先处理上面的提示', 'Deal with the message above first')) : t('接着说，Shift + Enter 换行', 'Go on. Shift + Enter for a new line');
    this.box.text.setAttribute('aria-label', t('消息', 'Message'));
    const c = this.choice, lead = x.team?.length;
    const working = s === 'working';
    this.box.tools(
      members().length > 1 ? h('label', { className: 'check' }, h('input', { type: 'checkbox', checked: !!this.toAll, onchange: (e) => { this.toAll = e.target.checked; } }), t('发给全部', 'To everyone')) : '',
      [lead || !canPlan(c.agent) ? '' : h('button', { type: 'button', className: 'pill plan', 'aria-pressed': String(!!c.plan), title: t('只做计划，不改文件，等你同意', 'Only plan and change nothing until you approve'), onclick: () => { this.picked = { ...c, plan: !c.plan }; render(); this.box.focus(); } }, icon('plan'), t('计划', 'Plan')),
        pill(modelName(c.agent, c.model), (e) => pickModel(e.currentTarget, c, [...usable().filter((a) => a.id === x.agent), ...(lead ? [] : usable().filter((a) => a.id !== x.agent && READABLE.includes(a.id)))], (agent, model) => { this.picked = { agent, model, plan: c.plan && canPlan(agent) }; render(); this.box.focus(); }), t('选择下一条消息用的型号', 'Model for the next message')),
        working ? h('button', { type: 'button', className: 'go', title: t('停止', 'Stop'), 'aria-label': t('停止', 'Stop'), onclick: (e) => act(e.currentTarget, () => api('POST', `/terminals/${x.id}/interrupt`)) }, icon('stop')) : '',
        h('button', { className: 'go p', disabled: stuck, title: t('发送', 'Send'), 'aria-label': t('发送', 'Send') }, icon('send'))]);
    const q = x.queued, other = c.agent !== x.agent;
    paint(this.queue, q ? h('div', { className: 'card' }, h('span', { className: 'g1' }, h('span', { className: q.error ? 'red' : 'dim' }, q.error || t(`做完后发给 ${modelName(q.agent, q.model)}：`, `Goes to ${modelName(q.agent, q.model)} afterwards: `)), ' ', q.text),
      q.error ? h('button', { type: 'button', className: 'btn', onclick: (e) => act(e.currentTarget, () => api('POST', `/workspaces/${w.id}/chat`, { text: q.text, agent: q.agent, model: q.model, plan: q.plan }).then(() => api('DELETE', `/workspaces/${w.id}/queue`))) }, t('重试', 'Retry')) : '',
      button('x', t('取消这条', 'Take it back'), (e) => act(e.currentTarget, () => api('DELETE', `/workspaces/${w.id}/queue`)))) : '',
    this.picked && this.changes(c) ? h('p', { className: 'dim' }, [
      working ? t('它做完手上的事后，新的选择才生效。', 'Your new choice applies once the current work is done.') : other ? t(`下一条起由 ${agentName(c.agent)} 接着做，它会看到之前的对话和文件。`, `${agentName(c.agent)} takes over from the next message, with the conversation and files so far.`) : c.model !== (x.model || '') ? t('下一条起使用新选的型号。', 'The new model is used from the next message on.') : '',
      !!c.plan === !!x.planning ? '' : c.plan ? t('下一条起先只做计划，不改文件。', 'From the next message on it only plans and changes nothing.') : t('下一条起可以动手改文件。', 'From the next message on it may change files.')].filter(Boolean).join(' ')) : '');
  }

  build(w, x, s, planning, asking, lost, there) {
    const place = there ? t('右边', 'on the right') : t('下面', 'below');
    const out = [], turns = [...(this.turns || [])];
    if (this.sent) turns.push({ ask: this.sent.text, agent: x.agent, start: new Date().toISOString() });
    this.byTurn = {};
    for (const e of this.events(x)) (this.byTurn[turnAt(turns, e.at)] ||= []).push({ ...e, event: true });
    turns.forEach((y, i) => {
      const end = i === turns.length - 1, live = end && (s === 'working' || !!this.sent);
      if (y.ask) out.push(h('div', { className: 'you' }, y.ask));
      if (x.plan && x.planState === 'approved' && i === turnAt(turns, x.planAt || x.log?.[0]?.at || turns[0].start)) out.push(h('details', {}, h('summary', {}, icon('chev'), t('你同意的分工', 'The plan you approved')), h('div', { className: 'plan' }, markdown(x.plan, h))));
      const doing = this.process(y, i, x, live, end);
      if (doing) out.push(doing);
      if (live) return;
      if (y.answer) out.push(h('div', { className: 'an' }, markdown(y.answer, h), h('div', { className: 'by' }, h('span', {}, agentName(y.agent) + (y.model ? ' · ' + modelLabel(y.agent, y.model) : '')), y.end ? h('span', {}, when(y.end)) : '',
        button('copy', t('复制', 'Copy'), (e) => act(e.currentTarget, () => navigator.clipboard.writeText(y.answer), t('已复制', 'Copied'))))));
      else if (end && x.halted) out.push(h('p', { className: 'dim' }, t('你停止了这次回答。', 'You stopped this answer.')));
      else if (!end) out.push(h('p', { className: 'dim' }, t('没有回答。', 'No answer.')));
    });
    if (this.turns && !turns.length) out.push(h('p', { className: 'dim' }, s === 'blocked' ? '' : t('还没有对话。', 'Nothing said yet.')));
    if (this.files.length && s !== 'working' && !this.child) out.push(fileList(this.ws, this.files, (path) => { this.preview.path = path; showFile(this); }));
    if (x.planning && !this.child && !this.sent && turns.at(-1)?.answer && ['done', 'idle', 'stopped'].includes(s)) out.push(h('div', { className: 'ready' }, icon('plan'),
      h('span', { className: 'g1' }, h('b', {}, t('这是计划，还没有开始做。', 'This is the plan. Work has not started.')), ' ', h('span', { className: 'dim' }, t('想调整，直接在下面说。', 'To adjust it, just say so below.'))),
      h('button', { type: 'button', className: 'btn p', onclick: (e) => act(e.currentTarget, () => this.approve()) }, t('同意，开始做', 'Approve and start'))));
    if (planning) out.push(...this.decide(x));
    else if (s === 'blocked' && x.menu || !['blocked'].includes(s) && asking?.menu) {
      const y = s === 'blocked' ? x : asking;
      out.push(menuCard(y, h('button', { type: 'button', className: 'dim', onclick: () => { if (y === x) { this.tab = x.id; setPanel('cli'); } else openHelper(y.id, 'cli'); } }, t('在命令行里看', 'See the command line')), 'talk ' + (this.child || this.ws)));
    } else if (asking) out.push(h('p', { className: 'amb' }, `${agentName(asking.agent)}：${asking.status.msg || stateText(asking)}`));
    else if (s === 'blocked') out.push(h('p', { className: 'amb' }, x.status.msg || (x.status.kind === 'setup' ? t('它在等你登录或确认，在' + place + '操作即可。登录只需要一次。', `It waits for a sign-in or a confirmation. Answer it ${place}. You sign in only once.`) : t('它在等你回答，在' + place + '操作即可。', `It waits for your answer ${place}.`))));
    else if (lost) out.push(h('p', { className: 'dim' }, s === 'stopped' ? t('它已停止，还没有给出结果。', 'It has stopped without a result.') : t('没有读到回答，请看' + place + '的命令行。', `No answer was found. See its command line ${place}.`)));
    return out;
  }

  // events is what happened between a lead and its helpers, as seen from x.
  events(x) {
    if (!this.child) return x.log || [];
    const lead = state.terminals.find((y) => y.id === x.parent);
    return [...(lead?.log || []).filter((e) => e.helper === x.id && ['ask', 'reply', 'more', 'merge'].includes(e.kind)).map((e) => ({ ...e, mine: true })), ...(x.log || [])];
  }

  // process tells what the agent did for one request, in the order it happened:
  // what it said, what it did, and what went on between it and its helpers.
  process(y, i, x, live, last) {
    const events = this.byTurn[i] || [];
    const steps = (y.steps || []).filter((p) => p.kind !== 'team');
    const all = [...steps, ...events].map((p, n) => ({ ...p, n })).sort((a, b) => (a.at && b.at ? new Date(a.at) - new Date(b.at) : 0) || a.n - b.n);
    if (!all.length && !live) return '';
    const parts = [];
    for (const p of all) {
      if (p.event || p.kind === 'say') parts.push(p);
      else if (parts.at(-1)?.group) parts.at(-1).group.push(p);
      else parts.push({ group: [p] });
    }
    const id = y.terminal + i;
    const rows = parts.map((p, n) => (p.event ? this.event(p) : p.group ? this.group(p.group, id + '/' + n, live && n === parts.length - 1) : h('p', { className: 'said' }, p.text)));
    if (live) {
      // A long story keeps its last part in view.
      const early = rows.length > 14 ? rows.splice(0, rows.length - 10) : [];
      const now = x.status.msg || (steps.length ? '' : t('正在处理', 'At work'));
      return h('div', { className: 'proc' }, early.length ? this.fold(id + '/early', t(`前面 ${early.length} 项`, `${early.length} earlier`), early) : '', rows,
        h('p', { className: 'now' }, mark('working'), h('span', {}, now || t('继续中', 'Going on')), x.status.children ? h('span', { className: 'dim' }, t(`${x.status.children} 个子代理`, `${x.status.children} subagent(s)`)) : ''));
    }
    const helpers = new Set(events.filter((e) => e.kind === 'start').map((e) => e.helper)).size;
    const label = [ms(y.end) > ms(y.start) ? t('用时 ', 'Took ') + span(new Date(y.end) - new Date(y.start)) : '', steps.length ? t(`${steps.length} 步`, `${steps.length} steps`) : '', helpers ? t(`${helpers} 个帮手`, `${helpers} helper(s)`) : ''].filter(Boolean).join(' · ');
    return this.fold(id, label || t('过程', 'What it did'), h('div', { className: 'proc' }, rows), last && (events.length > 0 || look(x) === 'blocked'));
  }

  // group sums up actions of the same moment: "read 2 files, ran 1 command".
  group(list, id, going) {
    const kinds = {};
    for (const p of list) (kinds[p.kind] ||= []).push(p.text);
    const label = Object.entries(kinds).map(([k, l]) => COUNTS(l.length)[k]).filter(Boolean).join(t('，', ', '));
    const latest = list.at(-1);
    return this.fold(id, [icon('tools'), h('span', {}, label), h('code', { className: 'el' }, latest.text)], h('div', { className: 'steps' }, list.map((p) => h('div', { className: 'step' }, h('span', { className: 'dim' }, STEPS()[p.kind]), h('code', {}, p.text)))), false, 'acts' + (going ? ' going' : ''));
  }

  event(e) {
    const y = state.terminals.find((z) => z.id === e.helper), name = y?.name || (y ? agentName(y.agent) : t('帮手', 'Helper'));
    const mine = !!e.mine;
    const say = {
      start: [t('启动', 'Started'), name], done: [name, t('交回结果', 'reported')], failed: [name, t('没有完成', 'did not finish')],
      ask: mine ? [t('问负责人', 'Asked the lead')] : [name, t('提问', 'asked')], reply: mine ? [t('负责人回复', 'The lead answered')] : [t('回复', 'Answered'), name],
      more: mine ? [t('负责人追加', 'The lead added')] : [t('追加给', 'Told'), name], merge: mine ? [t('负责人取回文件', 'The lead took the files')] : [t('取回文件', 'Took files of'), name],
    }[e.kind];
    return h('button', { type: 'button', className: `ev k-${e.kind}`, 'data-id': e.helper, title: e.text, disabled: mine || !y, onclick: () => openHelper(e.helper) }, agentIcon(y?.agent),
      h('span', { className: 'verb' }, say.map((w) => (w === name ? h('b', {}, w) : w)).flatMap((w, i) => (i ? [' ', w] : [w]))), h('span', { className: 'el dim g1' }, e.text), h('time', { className: 'dim' }, clock(e.at)));
  }

  fold(id, label, body, open = false, cls = '') {
    const now = this.open.has(id) ? this.open.get(id) : open;
    // Setting open fires toggle as well, which must not count as a choice.
    return h('details', { className: cls, open: now, ontoggle: (e) => { if (e.target.open !== (this.open.has(id) ? this.open.get(id) : open)) this.open.set(id, e.target.open); } }, h('summary', {}, icon('chev', 'turn'), label), body);
  }

  // decide shows a plan and asks the user about it.
  decide(x) {
    const note = this.note = this.note || h('textarea', { rows: 2 });
    note.placeholder = t('想改哪里？也可以在同意时补充要求', 'What should change? Or add something when you approve');
    note.setAttribute('aria-label', t('对分工的意见', 'Your remarks on the plan'));
    const answer = (approve) => async (e) => {
      if (!approve && !note.value.trim()) { toast(t('先写下想改哪里', 'Say what should change first'), true); return note.focus(); }
      if (await act(e.currentTarget, () => api('POST', `/terminals/${x.id}/plan`, { approve, note: note.value }))) note.value = '';
    };
    return [h('div', { className: 'plan' }, markdown(x.plan, h)), note, h('div', { className: 'ops' }, h('button', { type: 'button', className: 'btn p', onclick: answer(true) }, t('同意，开始', 'Approve and start')), h('button', { type: 'button', className: 'btn', onclick: answer(false) }, t('按意见修改', 'Ask for changes')))];
  }
}
const STEPS = () => ({ run: t('运行', 'Run'), edit: t('编辑', 'Edit'), read: t('读取', 'Read'), search: t('查找', 'Search'), web: t('上网', 'Web'), tool: t('工具', 'Tool') });
const COUNTS = (n) => ({ run: t(`运行 ${n} 条命令`, `ran ${n} command(s)`), edit: t(`编辑 ${n} 个文件`, `edited ${n} file(s)`), read: t(`读取 ${n} 个文件`, `read ${n} file(s)`), search: t(`查找 ${n} 次`, `searched ${n} time(s)`), web: t(`上网 ${n} 次`, `went online ${n} time(s)`), tool: t(`使用 ${n} 次工具`, `used ${n} tool(s)`) });

// ---------- accounts and what is left of their plans ----------

const inTime = (iso) => {
  const min = Math.round((new Date(iso) - Date.now()) / 60000);
  if (min <= 0) return t('即将重置', 'resets now');
  if (min < 60) return t(`${min} 分钟后重置`, `resets in ${min} min`);
  if (min < 48 * 60) return t(`${Math.floor(min / 60)} 小时${min % 60 ? ` ${min % 60} 分` : ''}后重置`, `resets in ${Math.floor(min / 60)} h${min % 60 ? ` ${min % 60} min` : ''}`);
  return t(`${new Date(iso).toLocaleDateString('zh-CN', { month: 'long', day: 'numeric' })} ${clock(iso)} 重置`, `resets ${new Date(iso).toLocaleDateString('en-US', { month: 'short', day: 'numeric' })}, ${clock(iso)}`);
};
const windowName = (w) => [w.minutes === 300 ? t('5 小时', '5 hours') : w.minutes === 10080 ? t('每周', 'Weekly') : w.minutes ? (w.minutes % 1440 ? t(`${+(w.minutes / 60).toFixed(1)} 小时`, `${+(w.minutes / 60).toFixed(1)} hours`) : t(`${w.minutes / 1440} 天`, `${w.minutes / 1440} days`)) : '', w.name].filter(Boolean).join(' · ');
// A window that has been reset since the numbers were read is empty again.
const usedNow = (w) => (w.resets && new Date(w.resets) < Date.now() ? 0 : w.used);
const meter = (used) => h('span', { className: 'meter' + (used >= 90 ? ' high' : used >= 75 ? ' some' : ''), role: 'img', 'aria-label': t(`已用 ${Math.round(used)}%`, `${Math.round(used)}% used`) }, h('i', { style: `width:${Math.min(100, used)}%` }));

let accountsBox = null, naming = ''; // the open dialog, and the agent that gets another account
function accountsDialog() {
  api('POST', '/usage').catch(() => {});
  const body = h('div', { className: 'acc' });
  const d = dialog(t('额度与账号', 'Usage and accounts'), [body], '', null, 'wide');
  d.addEventListener('close', () => { accountsBox = null; naming = ''; render(); });
  accountsBox = body;
  drawAccounts();
  render();
}

function drawAccounts() {
  for (const x of state.accounts || []) if (x.login) places.set(x.login.terminal, loginHost(x.agent));
  // Drawing again would take the cursor out of a terminal or a field.
  const key = JSON.stringify([state.accounts, naming, lang, Math.floor(Date.now() / 60000)]);
  if (accountsBox.key === key) return;
  accountsBox.key = key;
  const typed = accountsBox.querySelector('.name input')?.value, inside = accountsBox.querySelector('.signin')?.contains(document.activeElement);
  const login = (agent, account, out) => (e) => act(e.currentTarget, () => api('POST', `/agents/${agent}/login`, { account, out: !!out }));
  const leave = (x, a) => () => dialog(t('退出登录？', 'Sign out?'), [h('p', {}, a.id ? t(`“${a.name}”之后要重新登录才能用。`, `“${a.name}” has to sign in again before it can be used.`) : t(`你在 Narwhal 之外用的 ${x.name} 也会一起退出。`, `This also signs you out of ${x.name} outside of Narwhal.`))], t('退出登录', 'Sign out'), (b) => act(b, () => api('POST', `/agents/${x.agent}/login`, { account: a.id, out: true })));
  const list = state.accounts || [];
  paint(accountsBox, list.length ? '' : h('p', { className: 'dim' }, t('还没有安装任何 AI 的命令行。开始第一个对话时会自动安装。', 'No agent is installed yet. The first conversation installs one.')), list.map((x) => h('section', { 'data-id': x.agent },
    h('header', {}, agentIcon(x.agent), h('b', {}, x.name), h('span', { className: 'g1' }),
      x.canSwitch && naming !== x.agent ? h('button', { type: 'button', className: 'btn', 'data-id': x.agent, onclick: () => { naming = x.agent; drawAccounts(); accountsBox.querySelector('input')?.focus(); } }, icon('plus'), t('添加账号', 'Add an account')) : ''),
    x.accounts.map((a) => {
      const u = a.usage, many = x.accounts.length > 1;
      return h('div', { className: 'one' + (many && a.active ? ' on' : ''), 'data-id': a.id || 'own' },
        h('div', { className: 'who1' }, h('span', { className: 'el' }, a.id ? a.name : u?.email || t('我的账号', 'My account')), h('span', { className: 'dim el g1' }, [a.id && u?.email, u?.plan].filter(Boolean).join(' · ')),
          u && !u.signedIn ? h('button', { type: 'button', className: 'btn', onclick: login(x.agent, a.id) }, t('登录', 'Sign in')) : '',
          many ? (a.active ? h('span', { className: 'dim' }, t('使用中', 'In use')) : u?.signedIn ? h('button', { type: 'button', className: 'btn', onclick: (e) => act(e.currentTarget, () => api('POST', `/agents/${x.agent}/account`, { id: a.id })) }, t('切换到这个', 'Switch to it')) : '') : '',
          button('more', t(`${a.name || x.name} 的更多操作`, `More for ${a.name || x.name}`), (e) => menuOf(e.currentTarget, [
            ...(u?.signedIn ? [['x', t('退出登录', 'Sign out'), leave(x, a)]] : []),
            ...(a.id ? [['trash', t('移除这个账号', 'Remove this account'), () => act(null, () => api('DELETE', `/agents/${x.agent}/accounts/${a.id}`))]] : []),
            ['term', t('重新登录', 'Sign in again'), () => act(null, () => api('POST', `/agents/${x.agent}/login`, { account: a.id }))],
          ]))),
        !u ? h('p', { className: 'dim' }, t('正在读取…', 'Reading…')) : !u.signedIn ? h('p', { className: 'dim' }, u.error ? t(`没有读到：${u.error}`, `Not read: ${u.error}`) : t('还没有登录。', 'Not signed in.')) : [
          u.windows.map((w) => h('div', { className: 'win' }, h('span', { className: 'el' }, windowName(w)), meter(usedNow(w)), h('span', { className: 'num' }, Math.round(usedNow(w)) + '%'), h('span', { className: 'dim' }, w.resets ? inTime(w.resets) : ''))),
          u.windows.length ? '' : h('p', { className: 'dim' }, t('这个账号没有提供额度数字，例如用 API key 时。', 'There are no numbers for this account, for example with an API key.')),
          u.error ? h('p', { className: 'dim' }, t(`这是 ${clock(u.at)} 的数字，最新的没有读到：${u.error}`, `From ${clock(u.at)}. The latest could not be read: ${u.error}`)) : ''],
        x.login && x.login.account === a.id ? signInBox(x) : '');
    }),
    naming === x.agent ? h('div', { className: 'one name' }, h('input', { type: 'text', maxLength: 40, placeholder: t('给它起个名字，例如“工作”', 'A name for it, such as “Work”'), 'aria-label': t('账号名称', 'Name of the account'), onkeydown: (e) => { if (e.key === 'Enter') { e.preventDefault(); e.currentTarget.nextSibling.click(); } } }),
      h('button', { type: 'button', className: 'btn p', onclick: async (e) => { const name = e.currentTarget.previousSibling.value; if (await act(e.currentTarget, async () => { const { id } = await api('POST', `/agents/${x.agent}/accounts`, { name }); await api('POST', `/agents/${x.agent}/login`, { account: id }); })) { naming = ''; drawAccounts(); } } }, t('添加并登录', 'Add and sign in'))) : '',
    x.canSwitch ? '' : h('p', { className: 'dim' }, t(`${x.name} 同一时间只能登录一个账号，换账号请先退出再登录。`, `${x.name} has one account at a time. Sign out first to change it.`)))),
  h('p', { className: 'dim' }, t('数字由各家 CLI 提供，打开这里时更新。切换账号后，已有的对话从下一条消息起用新账号，之前的内容都在。', 'The CLIs provide these numbers, updated when you open this. After a switch, open conversations use the new account from their next message on and keep everything said so far.')));
  const field = accountsBox.querySelector('.name input');
  if (field && typed) field.value = typed;
  if (inside) for (const x of list) if (x.login) panes.get(x.login.terminal)?.focus();
}
// The terminals stay the same element, however often the dialog is drawn.
const loginHosts = {};
const loginHost = (agent) => (loginHosts[agent] ||= h('div', { className: 'signin' }));
const signInBox = (x) => h('div', { className: 'signbox' }, h('p', {}, x.login.running ? (x.login.out ? t('正在退出…', 'Signing out…') : t('请在打开的浏览器里登录；没有打开的话，照下面的提示做。', 'Sign in with the browser that opens, or follow the instructions below.')) : x.login.exitCode ? t('没有完成，下面是原因。', 'This did not work. The reason is below.') : t('完成了。', 'Done.'), ' ',
  h('button', { type: 'button', className: 'dim', onclick: (e) => act(e.currentTarget, () => api('DELETE', `/agents/${x.agent}/login`)) }, x.login.running ? t('取消', 'Cancel') : t('收起', 'Close'))), loginHost(x.agent));

// quota is one line at the bottom: how much of its tightest limit each agent
// has used. Everything else is behind a click.
function quota() {
  const rows = (state.accounts || []).map((x) => ({ x, w: x.accounts.find((a) => a.active)?.usage?.windows || [] })).filter((y) => y.w.length);
  return h('div', { className: 'quota' }, h('button', { type: 'button', className: 'g1', title: t('额度与账号', 'Usage and accounts'), 'data-id': 'quota', onclick: accountsDialog }, rows.length ? [h('span', {}, t('已用', 'Used')), rows.map(({ x, w }) => { const top = Math.round(Math.max(...w.map(usedNow))); return h('span', { className: 'uq' + (top >= 90 ? ' red' : top >= 75 ? ' amb' : ''), title: `${x.name} ${top}%` }, agentIcon(x.agent), h('span', {}, String(top), h('small', {}, '%'))); })] : t('额度与账号', 'Usage and accounts')),
    rows.length ? button('again', t('更新额度', 'Update the usage'), () => act(null, () => api('POST', '/usage'), t('正在更新', 'Updating'))) : '');
}

// ---------- a question of an agent ----------

// What the options of the CLIs mean. The wording of the CLI stays in view for
// all that goes further than this one time.
function optionText(o) {
  if (/^yes(, (proceed|run( the)? command|run it|allow( once)?|continue|accept))?( ?\(y\))?$/i.test(o)) return [t('允许这一次', 'Allow once')];
  if (/^yes.*(don.t ask again|always)/i.test(o)) return [/(conversation|session)/i.test(o) ? t('这次对话里都允许', 'Allow in this conversation') : t('以后都允许这一类', 'Always allow this kind'), o];
  if (/^yes.*trust/i.test(o)) return [t('信任这个文件夹', 'Trust this folder'), o];
  if (/^no\b/i.test(o)) return [t('拒绝', 'Deny')];
  return [o];
}

// What the user has ticked or written so far, by menu. Cards are drawn again
// while agents work, and must not lose it.
const drafts = new Map();

// menuCard shows the menu in which y waits: a button for each option, or boxes
// to tick, and a line for an answer in the user's own words.
const cards = new Map(); // drawn ones, by place, terminal, question and language
function menuCard(y, where, place) {
  const m = y.menu, key = [place, y.id, m.id, m.cut, lang].join();
  if (cards.has(key)) return cards.get(key);
  if (cards.size > 50) cards.clear();
  const own = y.id + m.id;
  if (!drafts.has(own)) { if (drafts.size > 50) drafts.clear(); drafts.set(own, { on: new Set(m.options.flatMap((o, i) => (o.on && !o.write ? [i] : []))), text: '' }); }
  const draft = drafts.get(own), write = m.options.some((o) => o.write);
  const el = h('section', { className: 'ask', 'data-id': y.id });
  cards.set(key, el);
  const stops = () => [...el.querySelectorAll('button, input, textarea')];
  const answer = async (c) => {
    stops().forEach((b) => { b.disabled = true; });
    if (await act(null, () => api('POST', `/terminals/${y.id}/answer`, { menu: m.id, option: 0, ...c }))) {
      // The same question can come again, and gets a new card then. If it stays,
      // the answer was lost on the way.
      cards.delete(key);
      drafts.delete(own);
      setTimeout(() => { if (el.isConnected && state.terminals.find((z) => z.id === y.id)?.menu?.id === m.id) stops().forEach((b) => { b.disabled = false; }); }, 4000);
    } else stops().forEach((b) => { b.disabled = false; });
  };
  const send = () => { const text = draft.text.trim(); if (m.multi ? draft.on.size || text : text) answer({ options: [...draft.on].sort(), text }); };
  const line = write && h('textarea', { rows: 1, value: draft.text, 'aria-label': t('自己写答案', 'Your own answer'), placeholder: m.multi ? t('还想补充什么？', 'Anything to add?') : t('或者直接写你的答案', 'Or write your own answer'), oninput: (e) => { draft.text = e.target.value; go.disabled = !ready(); }, onkeydown: (e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); } } });
  const ready = () => !!draft.text.trim() || m.multi && draft.on.size > 0;
  const go = h('button', { type: 'button', className: 'btn' + (m.multi ? ' p' : ''), disabled: !ready(), onclick: send }, m.multi ? t('提交', 'Submit') : t('发送', 'Send'));
  const question = y.status.kind === 'question';
  el.append(
    h('header', {}, agentIcon(y.agent), h('b', {}, `${y.name || agentName(y.agent)} ${stateText(y)}`), h('span', { className: 'g1' }), where || ''),
    ...(m.text ? [h('pre', {}, m.text.trim())] : []),
    ...(m.cut ? [h('p', { className: 'amb' }, t('内容较长，上面还有一部分没有显示。请在命令行里看完整内容再决定。', 'This is longer than shown. See all of it in the command line before you decide.'))] : []),
    h('div', { className: 'picks' + (question ? ' stack' : '') }, m.options.flatMap((o, i) => {
      if (o.write) return [];
      if (m.multi) return [h('label', { className: 'check' }, h('input', { type: 'checkbox', checked: draft.on.has(i), onchange: (e) => { if (e.target.checked) draft.on.add(i); else draft.on.delete(i); go.disabled = !ready(); } }), h('span', {}, o.label, o.more ? h('small', {}, o.more) : ''))];
      const [name, more] = question ? [o.label, o.more] : optionText([o.label, o.more].filter(Boolean).join(' '));
      return [h('button', { type: 'button', className: 'btn' + (i || m.cut || question ? '' : ' p'), title: o.label, onclick: () => answer({ option: i }) }, h('span', {}, name), more ? h('small', {}, more) : '')];
    })),
    ...(write || m.multi ? [h('div', { className: 'own' }, line || h('span', { className: 'g1' }), go)] : []));
  return el;
}

// ---------- how a team works together ----------

// Flow shows everyone who took part in the latest round: when they worked and
// waited along one line of time, and below what each helper is doing.
class Flow {
  constructor() {
    this.chart = h('div', { className: 'chart' });
    this.cards = h('div', { className: 'cards' });
    this.all = h('div', { className: 'bd' }, this.chart, this.cards);
    this.back = h('div', { className: 'fb inner' });
    this.one = h('div', { className: 'face' });
    this.el = h('div', { className: 'face flow' }, this.back, this.one, this.all);
  }

  update(x, lead) {
    const crew = crewOf(x), helpers = crew.map((c) => c.y), picked = helpers.find((y) => y.id === view.sel);
    const deep = new Map(crew.map((c) => [c.y.id, c.depth]));
    this.all.hidden = !!picked;
    this.back.hidden = this.one.hidden = !picked;
    for (const y of helpers) talkOf(helperOf(y)).track(y);
    if (picked) return this.drill(picked);
    const log = x.log || [], turns = lead.turns || [];
    // The round that is shown began with the last request that involved helpers.
    const at = log.length && turns.length ? turnAt(turns, log.at(-1).at) : turns.length - 1;
    const round = turns[at] || turns.at(-1), from = new Date(round?.start || x.startedAt).getTime();
    const next = ms(turns[at + 1]?.start) || Infinity;
    const live = [x, ...helpers].some((y) => look(y) === 'working') && next === Infinity;
    const spans = (talk, y) => (talk.turns || []).map((z, i, l) => [new Date(z.start || y.createdAt).getTime(), i === l.length - 1 && look(y) === 'working' ? Date.now() : new Date(z.end || z.start || y.createdAt).getTime(), z]).filter(([a, b]) => b >= from && a < next);
    const rows = [[x, lead], ...helpers.map((y) => [y, talkOf(helperOf(y))])].map(([y, talk]) => ({ y, talk, spans: spans(talk, y) })).filter((z) => z.y === x || z.spans.length || look(z.y) === 'working');
    const to = Math.max(from + 1000, ...rows.flatMap((z) => z.spans.map(([, b]) => b)), live ? Date.now() : 0);
    const pos = (ms) => Math.max(0, Math.min(100, ((ms - from) / (to - from)) * 100)).toFixed(2);
    const bar = (cls, a, b, title) => h('i', { className: cls, style: `left:${pos(a)}%;width:max(3px,${(pos(b) - pos(a)).toFixed(2)}%)`, title });
    const waits = (y) => { // from a question to its answer
      const out = []; let since = 0;
      for (const e of (state.terminals.find((z) => z.id === y.parent)?.log || []).filter((e) => e.helper === y.id)) { const ms = new Date(e.at).getTime(); if (e.kind === 'ask') since = ms; else if (since) { out.push([since, ms]); since = 0; } }
      return since ? [...out, [since, Date.now()]] : out;
    };
    paint(this.chart, h('div', { className: 'axis dim' }, h('span', {}, clock(from)), h('span', { className: 'g1' }), h('span', {}, live ? t('现在', 'Now') : clock(to)), h('span', { className: 'took' }, span(to - from))),
      rows.map(({ y, spans: l }) => h('button', { type: 'button', className: `lane ${y.agent}`, style: `--in:${deep.get(y.id) || 0}`, 'data-id': y.id, disabled: y === x, onclick: () => openHelper(y.id) },
        agentIcon(y.agent), h('span', { className: 'el' }, y === x ? t('负责人', 'Lead') : y.name || agentName(y.agent)),
        h('span', { className: 'track' }, l.map(([a, b, z]) => [bar('work', a, b, (z.ask || '').slice(0, 120)), (z.steps || []).filter((p) => p.at && p.kind !== 'say').slice(-60).map((p) => h('i', { className: 'tick', style: `left:${pos(new Date(p.at).getTime())}%` }))]), y === x ? '' : waits(y).filter(([a]) => a >= from && a < next).map(([a, b]) => bar('wait', a, b, t('等负责人回答', 'Waits for the lead')))),
        mark(look(y), stateText(y)))));
    const key = JSON.stringify([helpers.map((y) => [y.id, look(y), y.status, y.question, y.menu?.id, y.answer, talkOf(helperOf(y)).turns]), lang]);
    if (key === this.key) return;
    this.key = key;
    const top = this.all.scrollTop;
    const typing = this.cards.contains(document.activeElement) && document.activeElement;
    this.cards.replaceChildren(...(helpers.length ? crew.map((c) => this.card(c.y, c.depth)) : [h('p', { className: 'nil' }, x.status.kind === 'plan' ? t('你同意分工之后，帮手会出现在这里。', 'Helpers show up here once you approve the plan.') : t('还没有帮手。', 'No helpers yet.'))]));
    this.all.scrollTop = top;
    if (typing?.isConnected) typing.focus({ preventScroll: true });
  }

  card(y, depth) {
    const boss = depth && state.terminals.find((z) => z.id === y.parent);
    const talk = talkOf(helperOf(y)), turn = talk.turns?.at(-1), s = look(y);
    const steps = (turn?.steps || []).filter((p) => p.kind !== 'team').slice(-4);
    return h('section', { className: `card ${y.agent} ${s}`, style: `--in:${depth}`, 'data-id': y.id },
      h('header', {}, agentIcon(y.agent), h('button', { type: 'button', className: 'el', onclick: () => openHelper(y.id) }, h('b', {}, y.name || agentName(y.agent))), h('span', { className: 'dim el g1' }, agentName(y.agent) + (y.model ? ' · ' + modelLabel(y.agent, y.model) : '')),
        s === 'working' && turn?.start ? h('span', { className: 'dim' }, timer(turn.start)) : ms(turn?.end) > ms(turn?.start) ? h('span', { className: 'dim' }, span(new Date(turn.end) - new Date(turn.start))) : '', button('term', t('看它的命令行', 'Its command line'), () => openHelper(y.id, 'cli')), mark(s, stateText(y))),
      h('p', { className: 'task dim' }, boss ? h('span', { className: 'boss' }, t(`${boss.name || agentName(boss.agent)} 的帮手`, `Helper of ${boss.name || agentName(boss.agent)}`)) : '', turn?.ask || y.prompt),
      s === 'working' || !turn?.answer ? steps.map((p) => (p.kind === 'say' ? h('p', { className: 'said' }, p.text) : h('div', { className: 'step' }, h('span', { className: 'dim' }, STEPS()[p.kind]), h('code', { className: 'el' }, p.text)))) : h('div', { className: 'gist' }, markdown(turn.answer, h)),
      y.question ? h('p', { className: 'amb' }, t('问负责人：', 'Asks the lead: ') + y.question) : y.menu && s === 'blocked' ? menuCard(y, '', 'flow') : s === 'blocked' || s === 'error' ? h('p', { className: s === 'error' ? 'red' : 'amb' }, y.status.msg || stateText(y)) : '');
  }

  // drill shows one helper in full.
  drill(y) {
    const talk = talkOf(helperOf(y));
    const tab = (id, label) => h('button', { type: 'button', role: 'tab', 'aria-selected': String(view.inner === id), onclick: () => { view.inner = id; render(); } }, label);
    const [doing] = talk.update(helperOf(y), { alone: true, face: view.inner });
    paint(this.back, h('button', { type: 'button', className: 'f', 'data-id': y.id, onclick: () => { view.sel = null; render(); } }, icon('chev', 'left'), t('全部', 'Everyone')), agentIcon(y.agent), h('b', { className: 'el' }, y.name || agentName(y.agent)), doing, mark(look(y), stateText(y)),
      h('div', { className: 'seg', role: 'tablist' }, tab('chat', t('对话', 'Chat')), tab('cli', 'CLI')));
    if (this.one.firstChild !== talk.el) this.one.replaceChildren(talk.el);
  }
}
// turnAt finds the request during which something happened. Transcripts are
// written a moment after the events, hence the second.
const starts = new WeakMap(); // of a list of requests, as numbers that never go down
function turnAt(turns, iso) {
  if (!turns?.length) return 0;
  if (!starts.has(turns)) { let last = 0; starts.set(turns, turns.map((y) => (last = Math.max(last, ms(y.start))))); }
  const list = starts.get(turns), at = ms(iso) + 1000;
  let low = 0, high = list.length;
  while (low < high) { const mid = (low + high) >> 1; if (list[mid] <= at) low = mid + 1; else high = mid; }
  return Math.max(0, low - 1);
}
const helperOf = (y) => ({ key: y.id, ws: y.workspaceId, child: y.id, x: y, label: y.name || agentName(y.agent) });

function showFile() {
  if (sideBySide()) { view.face = 'prev'; render(); } else setPanel('prev');
}

// ---------- what is on the page ----------

const task_ = () => (view.page === 'task' ? taskOf(view.task) : null);
// A task is worked on by a team if its lead may start helpers, or has done so.
const crewed = (task) => { const x = task && task.list.length === 1 && leadOf(task.list[0].id); return !!x && (!!x.team?.length || !!helpersOf(x).length); };

// Members are the conversations of a task side by side: one, or one per agent
// that does the whole task.
function members() {
  const task = task_();
  if (!task) return [];
  const names = task.list.map((w) => { const x = leadOf(w.id); return x ? agentName(x.agent) : w.branch || w.name; });
  return task.list.map((w, i) => ({ key: w.id, ws: w.id, x: leadOf(w.id), label: names.filter((n) => n === names[i]).length > 1 ? `${names[i]} ${names.slice(0, i + 1).filter((n) => n === names[i]).length}` : names[i] }));
}
const sideBySide = () => members().filter(shown).length > 1;
const shown = (m) => (view.solo && members().some((y) => y.key === view.solo) ? m.key === view.solo : true);

function renderTask(task) {
  const now = members().filter(shown), one = now.length === 1;
  const talksNow = now.map(talkOf);
  // Moving an element would reset its scroll position and its terminal.
  if (talksNow.length !== panesRow.children.length || talksNow.some((c, i) => panesRow.children[i] !== c.el)) panesRow.replaceChildren(...talksNow.map((c) => c.el));
  const bits = now.map((m, i) => talksNow[i].update(m, { alone: one, face: one ? '' : view.face }));
  const tab = (id, label) => h('button', { type: 'button', role: 'tab', 'aria-selected': String(view.face === id), onclick: () => { view.face = id; render(); } }, label);
  paint(head, h('h1', { className: 'el', title: task.name, 'data-id': task.id }, task.name), h('span', { className: 'dim el x' + (one ? '' : ' g1') }, task.repo?.scratch ? '' : task.repo?.name || ''),
    one ? bits[0] : h('div', { className: 'seg', role: 'tablist', 'aria-label': t('看什么', 'Show') }, tab('chat', t('对话', 'Chat')), tab('cli', 'CLI'), tab('prev', t('预览', 'Preview')), tab('diff', t('改动', 'Changes'))),
    one && !view[panelKey()] ? h('button', { type: 'button', className: 'btn', onclick: () => setPanel(crewed(task) ? 'flow' : 'cli') }, icon(crewed(task) ? 'flow' : 'term'), crewed(task) ? t('流程', 'Flow') : 'CLI') : '',
    task.list[0].main ? '' : button('trash', t('移除', 'Remove'), () => removeTask(task)));
}
function talkOf(m) {
  if (!talks.has(m.key)) talks.set(m.key, new Talk(m));
  const talk = talks.get(m.key);
  talk.x = m.x;
  return talk;
}

// ---------- a new conversation ----------

const SCRATCH = 'scratch';
const start = {
  box: new Box(() => start.run(), 3),
  extra: h('div', { className: 'more' }),
  ways: h('div', { className: 'ways', role: 'radiogroup' }),
  load() {
    const old = JSON.parse(localStorage.start || '{}'), can = usable();
    const known = (m) => m && can.some((a) => a.id === m.agent);
    const first = { agent: (can.find((a) => a.installed) || can[0])?.id, model: '' };
    this.now = {
      repo: old.repo, way: old.way || 'one', one: known(old.one) ? old.one : first,
      each: (old.each || []).filter(known), lead: known(old.lead) ? old.lead : first, team: (old.team || []).filter(known),
      plan: old.plan !== false, nested: old.nested !== false, planning: !!old.planning, subagents: old.subagents !== false, delegate: old.delegate !== false,
    };
    const other = can.filter((a) => a.canLead).sort((a, b) => b.installed - a.installed).map((a) => ({ agent: a.id, model: '' }));
    if (!this.now.each.length) this.now.each = other.slice(0, 2);
    if (!this.now.team.length) this.now.team = other.filter((m) => m.agent !== this.now.lead.agent).filter((m, i) => !i || can.find((a) => a.id === m.agent).installed);
  },
  draw() {
    if (!this.now) this.load();
    const n = this.now, repos = state.repos.filter((r) => !r.scratch);
    if (n.repo !== SCRATCH && !repos.some((r) => r.id === n.repo)) n.repo = repos[0]?.id || SCRATCH;
    const repo = repos.find((r) => r.id === n.repo);
    const set = (f) => { f(); localStorage.start = JSON.stringify(n); render(); };
    const ways = { one: [t('一个 AI', 'One AI'), t('直接对话，由它完成', 'Talk to it, it does the work')], many: [t('各做一份', 'Each on its own'), t('几个 AI 做同一件事，我来比较', 'Several do the same, you compare')], team: [t('团队协作', 'A team'), t('一个负责，分工给其他', 'One leads and hands out the work')] };
    this.ways.setAttribute('aria-label', t('怎么做', 'How'));
    paint(this.ways, Object.entries(ways).map(([id, [name, hint]]) => { const way = id === 'many' ? 'each' : id; return h('button', { type: 'button', role: 'radio', 'aria-checked': String(n.way === way), onclick: () => set(() => { n.way = way; }) }, icon(id), h('b', {}, name), h('span', { className: 'dim' }, hint)); }));
    const model = (m, agents, put, label) => pill(modelName(m.agent, m.model), (e) => pickModel(e.currentTarget, m, agents, (agent, name) => set(() => put({ agent, model: name }))), label);
    const crew = usable().filter((a) => a.canLead);
    this.box.text.placeholder = t('描述你想要的结果，Enter 开始', 'Describe the result you want, Enter to start');
    this.box.text.setAttribute('aria-label', t('要做什么', 'What should be done'));
    this.box.tools([
      h('button', { type: 'button', className: 'pill', title: repo?.path || '', onclick: (e) => menuOf(e.currentTarget, [
        ['chat', t('不用文件夹，只是聊聊', 'No folder, just talk'), () => set(() => { n.repo = SCRATCH; })],
        ...repos.map((r) => ['fold', r.name, () => set(() => { n.repo = r.id; })]),
        ['plus', t('添加文件夹…', 'Add a folder…'), repoDialog],
      ]) }, icon(repo ? 'fold' : 'chat'), h('span', { className: 'el' }, repo ? repo.name : t('不用文件夹', 'No folder')), icon('pick'))],
    [n.way === 'one' ? model(n.one, usable(), (m) => { n.one = m; }, t('型号', 'Model')) : n.way === 'team' ? model(n.lead, crew, (m) => { n.lead = m; }, t('负责人', 'Lead')) : '',
      h('button', { className: 'go p', title: t('开始', 'Start'), 'aria-label': t('开始', 'Start') }, icon('send'))]);
    const rows = (list, max, add) => h('ul', { className: 'ch' }, list.map((m, i) => h('li', {}, model(m, n.way === 'team' ? crew : usable(), (x) => { list[i] = x; }, t(`第 ${i + 1} 个`, `Number ${i + 1}`)), h('span', { className: 'g1' }), usable().find((a) => a.id === m.agent)?.installed ? '' : h('span', { className: 'dim' }, t('首次使用时自动安装', 'Installed on first use')),
      list.length > 1 ? button('x', t(`去掉第 ${i + 1} 个`, `Remove number ${i + 1}`), () => set(() => list.splice(i, 1))) : '')),
    list.length < max ? h('li', {}, h('button', { type: 'button', className: 'add', onclick: () => set(() => { const rest = usable().filter((a) => a.canLead && !list.some((m) => m.agent === a.id)); list.push({ agent: (rest[0] || usable()[0]).id, model: '' }); }) }, icon('plus'), add)) : '');
    const plans = n.way !== 'team' && (n.way === 'one' ? [n.one] : n.each).every((m) => canPlan(m.agent));
    const tick = (key, label) => h('label', { className: 'check' }, h('input', { type: 'checkbox', checked: n[key], onchange: (e) => set(() => { n[key] = e.target.checked; }) }), label);
    paint(this.extra, n.way === 'each' ? [h('h2', {}, t('谁来做', 'Who does it')), rows(n.each, 8, t('再加一个', 'Add one'))] : n.way === 'team' ? [h('h2', {}, t('可以找的帮手', 'Helpers it may start')), rows(n.team, 4, t('再加一个', 'Add one'))] : '',
      h('div', { className: 'ticks' }, n.way === 'team' ? [tick('plan', t('先给我看分工，同意后再开始', 'Show me the plan before anyone starts')), tick('nested', t('帮手可以再找帮手，最多 4 层', 'Helpers may have helpers, up to 4 levels'))] : [plans ? tick('planning', t('先出计划，我同意后再动手', 'Plan first, start when I approve')) : '', tick('subagents', t('允许建立子代理', 'Allow subagents')), tick('delegate', t('允许委托给其他模型', 'Allow handing parts to other models'))]),
      h('p', { className: 'dim' }, repo ? t(`在 ${repo.name} 的副本里工作，你点“采用”之前，原来的文件不会变。`, `Works on a copy of ${repo.name}. Your files stay as they are until you apply a result.`) : t('不碰你的任何文件夹。做出来的文件可以在对话里下载。', 'Touches none of your folders. Files it makes can be downloaded from the conversation.')));
  },
  async run() {
    const n = this.now;
    if (this.busy) return;
    this.busy = true;
    if ('Notification' in window && Notification.permission === 'default') Notification.requestPermission();
    const made = await act(this.box.right.querySelector('.go'), () => api('POST', '/workspaces', { repoId: n.repo, prompt: this.box.value,
      ...(n.way === 'team' ? { lead: n.lead, team: n.team, planFirst: n.plan, levels: n.nested ? 4 : 1 } : { agents: (n.way === 'one' ? [n.one] : n.each).map((m) => ({ ...m, count: 1 })), subagents: n.subagents, delegate: n.delegate, planning: n.planning && (n.way === 'one' ? [n.one] : n.each).every((m) => canPlan(m.agent)) }) }));
    this.busy = false;
    if (!made) return;
    this.box.value = '';
    state = await api('GET', '/state');
    view.face = 'chat';
    openTask(made[0].taskId);
  },
};
function newIn(repo) { if (!start.now) start.load(); start.now.repo = repo; go('new'); }

// ---------- overview ----------

const filter = h('input', { type: 'text', oninput: () => render() });
function renderHome() {
  filter.placeholder = t('筛选', 'Filter');
  filter.setAttribute('aria-label', t('筛选', 'Filter'));
  if (head.firstChild?.dataset?.home !== lang) head.replaceChildren(h('h1', { className: 'g1', 'data-home': lang }, t('总览', 'Overview')), filter, h('button', { type: 'button', className: 'btn p', onclick: () => go('new') }, t('新对话', 'New conversation')));
  const q = filter.value.trim().toLowerCase();
  const all = tasks().filter((x) => !x.list[0]?.archived).map((x) => ({ ...x, terms: taskTerms(x).filter((y) => y.agent !== 'shell') })).filter((x) => x.terms.length && (!q || `${x.name} ${x.repo?.name} ${agentNames(x)}`.toLowerCase().includes(q)));
  const group = (label, states) => {
    const list = all.filter((x) => states.includes(overall(x.terms))).sort((a, b) => ms(b.at) - ms(a.at));
    if (!list.length) return '';
    return h('section', {}, h('h2', { className: 'gh' }, label, h('span', { className: 'dim' }, list.length)), list.map((x) => {
      const s = overall(x.terms), lead = x.terms.findLast((y) => look(y) === s && !y.parent) || x.terms.find((y) => look(y) === s), kept = x.list.some((w) => w.accepted) && s === 'done';
      return h('button', { type: 'button', className: 'tr ' + s, 'data-id': x.id, oncontextmenu: (e) => taskMenu(e, x), onclick: () => openTask(x.id), onkeydown: (e) => { const d = { ArrowDown: 1, ArrowUp: -1 }[e.key]; if (d) { e.preventDefault(); const l = [...board.querySelectorAll('.tr')]; l[l.indexOf(e.currentTarget) + d]?.focus(); } } },
        mark(kept ? 'kept' : s, stateText(lead)),
        h('span', { className: 't1' }, h('b', { className: 'el' }, x.name), h('span', { className: 'el ' + (s === 'blocked' ? 'amb' : s === 'error' ? 'red' : 'dim') }, s === 'blocked' ? `${agentName(lead.agent)} ${lead.status.msg || stateText(lead)}` : s === 'error' ? lead.status.msg || stateText(lead) : s === 'working' ? lead.status.msg : lead.answer)),
        h('span', { className: 'ags dim' }, [...new Set([...x.terms, ...x.copies.flatMap((w) => termsOf(w.id))].filter((y) => y.agent !== 'shell').map((y) => y.agent))].map((a) => agentIcon(a)), h('span', { className: 'el' }, agentNames(x))), h('span', { className: 'fo dim el' }, x.repo?.scratch ? '' : x.repo?.name || ''), h('span', { className: 'dim el at' }, s === 'working' ? timer(began(lead)) : when(x.at)));
    }));
  };
  paint(board, all.length ? [group(t('需要处理', 'Needs you'), ['blocked']), group(t('出错', 'Failed'), ['error']), group(t('工作中', 'Working'), ['working']), group(t('已完成', 'Done'), ['done', 'idle']), group(t('已停止', 'Stopped'), ['stopped'])]
    : h('p', { className: 'nil' }, q ? t('没有符合的对话。', 'Nothing matches.') : t('还没有对话。', 'No conversations yet.')));
}
function agentNames(task) {
  const names = [...new Set(taskTerms(task).filter((x) => x.agent !== 'shell' && !x.parent).map((x) => agentName(x.agent)))];
  return names.join(t('、', ', '));
}

// ---------- changes ----------

class Diff {
  constructor(ws) { this.ws = ws; this.el = h('div', { className: 'face review' }); this.message = ''; }
  set(data) { const s = JSON.stringify(data); if (s !== this.raw) { this.raw = s; this.data = data; this.key = ''; } }
  load() { return talks.get(this.ws)?.load() || [...talks.values()].find((x) => x.ws === this.ws)?.load(); }
  // Rebuilding the page would drop half-typed text, so only do it when what it shows changed.
  sync() {
    const notes = state.notes.filter((n) => n.workspaceId === this.ws);
    const targets = termsOf(this.ws).filter((x) => x.running && x.agent !== 'shell');
    const key = JSON.stringify([notes, targets.map((x) => x.id), this.draft && this.draft.at, !!this.data, lang]);
    if (key === this.key) return;
    this.key = key;
    const top = this.el.scrollTop;
    this.el.replaceChildren(...this.build(notes, targets));
    this.el.scrollTop = top;
    this.el.querySelector('.note textarea')?.focus({ preventScroll: true });
  }
  build(notes, targets) {
      if (!this.data) return [h('div', { className: 'empty dim' }, t('正在读取改动…', 'Reading changes…'))];
    const d = this.data;
    const blocks = d.files.map((f) => this.file(f, notes));
    const shown = new Set(blocks.flatMap((b) => b.noteIds));
    const lost = notes.filter((n) => !shown.has(n.id));
    const refresh = h('button', { className: 'btn', onclick: () => this.load() }, t('刷新', 'Refresh'));
    const files = h('div', { className: 'files' },
      h('div', {},
        h('div', { className: 'btns' }, h('strong', { className: 'g1' }, t(`${d.files.length} 个文件`, `${d.files.length} file(s)`)), refresh),
        d.files.map((f, i) => h('button', { className: 'navrow', title: f.path, onclick: () => blocks[i].el.scrollIntoView({ block: 'start' }) },
          h('span', { className: 'g1 el' }, f.path.split('/').pop(), h('small', { className: 'el' }, f.path.split('/').slice(0, -1).join('/'))),
          h('span', { className: 'mono' }, h('span', { className: 'plus' }, '+' + f.added), ' ', h('span', { className: 'minus' }, '−' + f.removed))))),
      this.ship(d));
    const right = h('div', { className: 'diffs' },
      notes.length ? this.sendBar(notes, targets) : '',
      lost.map((n) => this.note(n, `${n.file}:${n.line} `)),
      blocks.map((b) => b.el),
      d.files.length ? '' : h('div', { className: 'empty' }, h('h2', {}, t('还没有改动', 'No changes yet')),
        h('p', {}, t('agent 改了文件之后会显示在这里，刷新即可看到。', 'Files the agent changes show up here after a refresh.'))));
    return [files, right];
  }

  sendBar(notes, targets) {
    const select = h('select', { 'aria-label': t('发送给', 'Send to'), onchange: (e) => { this.target = e.target.value; } },
      targets.map((x) => h('option', { value: x.id, selected: x.id === this.target }, agentName(x.agent))));
    return h('div', { className: 'sendbar' },
      h('span', { className: 'g1' }, t(`${notes.length} 条批注待发送`, `${notes.length} note(s) to send`),
        targets.length ? '' : t('，但这里没有运行中的 agent', ', but no agent is running here')),
      targets.length > 1 ? select : '',
      h('button', {
        className: 'btn p', disabled: !targets.length,
        onclick: async (e) => {
          const id = targets.length > 1 ? select.value : targets[0].id;
          if (await act(e.currentTarget, () => api('POST', `/workspaces/${this.ws}/notes/send`, { terminalId: id }))) { if (sideBySide()) { view.face = 'chat'; render(); } }
        },
      }, t('发送给 agent', 'Send to agent')));
  }

  file(f, notes) {
    const mine = notes.filter((n) => n.file === f.path);
    const noteIds = [];
    const rows = f.hunks.flatMap((hunk) => [
      h('div', { className: 'hunk' }, hunk.header),
      ...hunk.lines.flatMap((l) => {
        const side = l.op === '-' ? 'old' : 'new';
        const line = l.op === '-' ? l.old : l.new;
        const at = `${f.path}|${side}|${line}`;
        const here = mine.filter((n) => n.side === side && n.line === line);
        noteIds.push(...here.map((n) => n.id));
        return [
          h('div', { className: 'ln' + (l.op === '+' ? ' add' : l.op === '-' ? ' del' : '') },
            h('span', {}, l.old || ''), h('span', {}, l.new || ''),
            h('button', { title: t('添加批注', 'Add a note'), 'aria-label': t(`在第 ${line} 行添加批注`, `Add a note on line ${line}`), onclick: () => { this.draft = { at, text: '' }; render(); } }, l.op === ' ' ? '·' : l.op),
            h('span', { className: 'code' }, l.text)),
          ...here.map((n) => this.note(n)),
          this.draft?.at === at ? this.editor({ file: f.path, side, line, code: l.text }) : '',
        ];
      }),
    ]);
    const label = { added: t('新增', 'added'), deleted: t('删除', 'deleted'), renamed: t('重命名', 'renamed') }[f.status];
    const el = h('section', { className: 'file' },
      h('header', {}, h('code', { className: 'g1 el', title: f.path }, f.oldPath ? `${f.oldPath} → ${f.path}` : f.path), label ? h('span', { className: 'dim' }, label) : ''),
      h('div', { className: 'scroll' }, h('div', { className: 'lines' }, rows,
        f.binary ? h('div', { className: 'hunk' }, t('二进制文件', 'Binary file')) : '',
        f.truncated ? h('div', { className: 'hunk' }, t('文件太大，后面的改动没有显示', 'Too large, the rest is not shown')) : '')));
    return { el, noteIds };
  }

  note(n, prefix = '') {
    return h('div', { className: 'note' }, h('div', { className: 'box' }, h('span', { className: 'g1' }, prefix ? h('code', {}, prefix) : '', n.body),
      h('button', { className: 'btn', onclick: (e) => act(e.currentTarget, () => api('DELETE', `/notes/${n.id}`)) }, t('删除', 'Delete'))));
  }

  editor(where) {
    const text = h('textarea', {
      rows: 3, value: this.draft.text, placeholder: t('想让 agent 怎么改？', 'What should the agent change?'), 'aria-label': t('批注', 'Note'),
      oninput: (e) => { this.draft.text = e.target.value; },
      onkeydown: (e) => {
        if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) e.target.form.requestSubmit();
        if (e.key === 'Escape') { this.draft = null; render(); }
      },
    });
    return h('div', { className: 'note' }, h('form', {
      onsubmit: async (e) => {
        e.preventDefault();
        if (!text.value.trim()) return;
        if (await act(e.submitter, () => api('POST', `/workspaces/${this.ws}/notes`, { ...where, body: text.value }))) { this.draft = null; render(); }
      },
    }, text, h('div', { className: 'btns' }, h('button', { className: 'btn p' }, t('添加批注', 'Add note')),
      h('button', { type: 'button', onclick: () => { this.draft = null; render(); } }, t('取消', 'Cancel')))));
  }

  ship(d) {
    const w = wsOf(this.ws);
    if (repoOf(w)?.folder || w.parent) return ''; // commits mean nothing there, results are applied on the result page
    const msg = h('textarea', { rows: 2, value: this.message, placeholder: t('提交说明', 'Commit message'), 'aria-label': t('提交说明', 'Commit message'), oninput: (e) => { this.message = e.target.value; } });
    const run = (path, body, text) => async (e) => {
      const out = await act(e.currentTarget, () => api('POST', `/workspaces/${w.id}/${path}`, body?.()), text);
      if (out && path === 'commit') this.message = '';
      if (out) this.load();
    };
    return h('div', { className: 'ship' },
      h('small', { className: 'dim' }, w.main ? '' : t(`领先 ${w.base} ${d.commits} 个提交`, `${d.commits} commit(s) ahead of ${w.base}`), !w.main && d.dirty ? t('，有未提交的改动', ', with uncommitted changes') : ''),
      msg,
      h('button', { className: 'btn' + (d.dirty ? ' p' : ''), disabled: !d.dirty, onclick: run('commit', () => ({ message: this.message }), t('已提交', 'Committed')) }, t('提交全部改动', 'Commit all changes')),
      h('div', { className: 'btns' },
        h('button', { className: 'btn', onclick: run('push', null, t('已推送', 'Pushed')) }, t('推送', 'Push')),
        w.main ? '' : h('button', { className: 'btn', disabled: d.dirty || !d.commits, onclick: () => prDialog(w) }, t('创建 PR', 'Create PR')),
        w.main ? '' : h('button', { className: 'btn', disabled: d.dirty || !d.commits, onclick: run('merge', null, t(`已合并到 ${w.base}`, `Merged into ${w.base}`)) }, t(`合并到 ${w.base}`, `Merge into ${w.base}`))));
  }
}

// ---------- dialogs ----------

function dialog(title, fields, submitText, onSubmit, className) {
  const submit = submitText && h('button', { className: 'btn p' }, submitText);
  const d = h('dialog', { className: 'dg ' + (className || ''), onclose: () => { document.body.append(toasts); d.remove(); }, onclick: (e) => { if (e.target === d) d.close(); } },
    title ? h('h2', {}, title) : '',
    h('form', {
      onsubmit: async (e) => { e.preventDefault(); if (await onSubmit(submit)) d.close(); },
    }, fields, submit ? h('div', { className: 'ops end' }, h('button', { type: 'button', className: 'btn', onclick: () => d.close() }, t('取消', 'Cancel')), submit) : ''));
  document.body.append(d);
  d.showModal();
  return d;
}
const field = (label, input, hint) => h('label', { className: 'field' }, h('span', {}, label), input, hint ? h('small', { className: 'dim' }, hint) : '');

function repoDialog() {
  const path = h('input', { className: 'mono', required: true, 'aria-label': t('文件夹的完整路径', 'Full path of the folder'), oninput: () => { turn++; clearTimeout(typing); typing = setTimeout(() => show(path.value.trim(), true), 300); } });
  const list = h('div', { className: 'folders', role: 'group', 'aria-label': t('里面的文件夹', 'Folders inside') });
  const up = h('button', { type: 'button', onclick: () => show(up.value) }, t('上一级', 'Up'));
  const note = h('small', { role: 'status' });
  let typing, turn = 0;
  // show lists what is inside a folder. While the user types, a path that does
  // not exist yet is no error.
  async function show(to, typed) {
    const mine = ++turn;
    clearTimeout(typing);
    let at;
    try { at = await api('GET', '/folders?path=' + encodeURIComponent(to)); } catch (e) {
      if (mine !== turn) return;
      if (typed) { list.replaceChildren(); note.textContent = ''; submit().disabled = false; } else toast(e.message, true);
      return;
    }
    if (mine !== turn) return;
    if (!typed) { path.value = at.path; path.scrollLeft = path.scrollWidth; }
    up.value = at.parent;
    up.disabled = !at.parent;
    submit().disabled = at.tooBroad;
    note.textContent = at.tooBroad ? t('范围太大，请再点进一个文件夹。', 'Too broad. Open a folder inside it.') : t(`将添加“${at.name}”。`, `“${at.name}” will be added.`);
    list.replaceChildren(...at.folders.map((f) => h('button', { type: 'button', className: 'navrow', onclick: () => show(f.path) },
      icon('fold'), h('span', { className: 'g1 el' }, f.name), f.git ? h('span', { className: 'dim' }, 'Git') : '')),
    ...(at.folders.length ? [] : [h('p', { className: 'dim' }, t('里面没有其他文件夹。', 'No folders inside.'))]));
    list.scrollTop = 0;
  }
  const submit = () => d.querySelector('button.p');
  const d = dialog(t('添加文件夹', 'Add a folder'), [
    h('div', { className: 'field' }, h('div', { className: 'pathrow' }, up, path), list, note),
    h('small', { className: 'dim' }, t('普通文件夹和 Git 仓库都可以。agent 在副本里工作，你点“采用”之前，原来的文件不会变。请只添加内容可信的文件夹：agent 会读取里面的文件，也可能运行里面的代码。', 'A plain folder or a Git repository. Agents work on a copy, and your files stay as they are until you apply a result. Only add folders whose content you trust: agents read the files and may run code in them.')),
  ], t('添加', 'Add'), (b) => act(b, () => api('POST', '/repos', { path: path.value.trim() })));
  show('');
}
function repoSettings(r) {
  const base = h('input', { value: r.baseBranch, className: 'mono', required: true });
  const setup = h('textarea', { rows: 4, value: r.setup, className: 'mono', placeholder: 'cp "$NARWHAL_REPO_PATH/.env" .\nnpm install' });
  const remove = h('button', { type: 'button', className: 'btn red', onclick: async (e) => { if (await act(e.currentTarget, () => api('DELETE', `/repos/${r.id}`))) { d.close(); go('home'); } } }, t('从列表移除', 'Remove from list'));
  const d = dialog(r.name, [
    r.folder ? '' : field(t('基准分支', 'Base branch'), base, t('新任务从这个分支开出，也合并回这里。', 'New tasks branch off here and merge back here.')),
    field(t('初始化脚本', 'Setup script'), setup, t('在每个新副本里先运行它，再启动 agent。$NARWHAL_REPO_PATH 是原来的路径。', 'Runs in every new copy before the agent starts. $NARWHAL_REPO_PATH is the original path.')),
    h('div', {}, h('button', { type: 'button', className: 'btn', onclick: (e) => act(e.currentTarget, async () => {
      const w = state.workspaces.find((y) => y.repoId === r.id && y.main);
      if (!termsOf(w.id).length) await api('POST', `/workspaces/${w.id}/terminals`, { agent: 'shell' });
      state = await api('GET', '/state');
      d.close();
      openTask(taskIdOf(w));
    }) }, r.folder ? t('打开原文件夹', 'Open the original folder') : t('打开主仓库', 'Open the main checkout')), h('small', { className: 'dim' }, ' ', t('在里面使用终端', 'To use a terminal in it'))),
    h('div', {}, remove, h('small', { className: 'dim' }, ' ', t('不会删除磁盘上的文件', 'Leaves the files on disk'))),
  ], t('保存', 'Save'), (b) => act(b, () => api('PATCH', `/repos/${r.id}`, { baseBranch: base.value.trim(), setup: setup.value })));
}

function prDialog(w) {
  const title = h('input', { value: w.name, required: true, autofocus: true });
  const body = h('textarea', { rows: 6 });
  dialog(t('创建 PR', 'Create a pull request'), [field(t('标题', 'Title'), title), field(t('说明', 'Description'), body, t(`会先推送 ${w.branch}，再用 gh 向 ${w.base} 开 PR。`, `Pushes ${w.branch}, then opens a pull request against ${w.base} with gh.`))],
    t('推送并创建', 'Push and create'), async (b) => {
      const out = await act(b, () => api('POST', `/workspaces/${w.id}/pr`, { title: title.value, body: body.value }));
      if (out) toast(t('PR 已创建：', 'Created: ') + out.url);
      return out;
    });
}
function removeTask(task) {
  const remove = async (list, force) => {
    const dirty = [];
    for (const w of list) {
      try {
        removing.add(w.id);
        const out = await api('DELETE', `/workspaces/${w.id}${force ? '?force=1' : ''}`).finally(() => removing.delete(w.id));
        if (out.keptBranch) toast(t(`分支 ${w.branch} 有未合并的提交，已保留。`, `Branch ${w.branch} has unmerged commits and was kept.`));
      } catch (e) {
        const changes = force ? null : await api('GET', `/workspaces/${w.id}/diff`).catch(() => null);
        if (!changes?.dirty && !(changes?.commits && repoOf(w)?.folder)) throw e;
        dirty.push(w);
      }
    }
    state = await api('GET', '/state').catch(() => state);
    if (!dirty.length) go('home');
    else setTimeout(() => dialog(t('还有没采用的文件', 'Some files were not applied'), [h('p', { style: 'margin:0' }, t('继续会永久丢弃它们，无法恢复。', 'Going on discards them for good.'))],
      t('丢弃并移除', 'Discard and remove'), (b) => act(b, () => remove(dirty, true))));
    return true;
  };
  dialog(t(`移除“${task.name}”？`, `Remove “${task.name}”?`), [h('p', { style: 'margin:0' }, t('会停止里面的 agent，并删除它们的工作目录。已采用的文件不受影响。', 'Stops its agents and deletes their folders. Files you applied stay.'))],
    t('移除', 'Remove'), (b) => act(b, () => remove(task.list)));
}
const isQuickKey = (e) => e.type === 'keydown' && e.key.toLowerCase() === 'k' && !e.altKey && (isMac ? e.metaKey : e.ctrlKey && (e.shiftKey || !e.target.closest?.('.xterm')));
function quickOpen() {
  if (document.querySelector('dialog[open]') || !state) return;
  const list = h('div', { className: 'opts', role: 'listbox' });
  let hits = [], at = 0;
  const pick = (i) => { d.close(); hits[i]?.run(); };
  const draw = () => [...list.children].forEach((el, i) => { el.setAttribute('aria-selected', String(i === at)); if (i === at) el.scrollIntoView({ block: 'nearest' }); });
  const fill = () => {
    const q = input.value.trim().toLowerCase();
    hits = [{ icon: icon('plus'), name: t('新对话', 'New conversation'), run: () => go('new') }, { icon: icon('list'), name: t('总览', 'Overview'), run: () => go('home') }, { icon: icon('fold'), name: t('添加文件夹', 'Add a folder'), run: repoDialog },
      ...tasks().sort((a, b) => rank[overall(taskTerms(b))] - rank[overall(taskTerms(a))]).map((x) => ({ icon: mark(overall(taskTerms(x))), name: x.name, note: x.repo?.scratch ? '' : x.repo?.name, run: () => openTask(x.id) }))]
      .filter((x) => `${x.name} ${x.note || ''}`.toLowerCase().includes(q)).slice(0, 40);
    at = 0;
    list.replaceChildren(...hits.map((x, i) => h('button', { type: 'button', role: 'option', onclick: () => pick(i) }, x.icon, h('span', { className: 'g1 el' }, x.name), h('span', { className: 'dim' }, x.note || ''))));
    draw();
  };
  const input = h('input', { type: 'text', autofocus: true, placeholder: t('查找对话或操作', 'Find a conversation or an action'), 'aria-label': t('查找', 'Find'), oninput: fill,
    onkeydown: (e) => { const s = { ArrowDown: 1, ArrowUp: -1 }[e.key]; if (s) { e.preventDefault(); at = (at + s + hits.length) % (hits.length || 1); draw(); } } });
  const d = dialog('', [h('div', {}, input, list)], '', () => { pick(at); return true; }, 'pal');
  fill();
}
addEventListener('keydown', (e) => {
  if (isQuickKey(e)) { e.preventDefault(); return quickOpen(); }
  if (e.key.toLowerCase() === 'n' && !e.ctrlKey && !e.metaKey && !e.altKey && state && !document.querySelector('dialog[open]') && !e.target.closest('input, textarea, select, .xterm, [popover]')) { e.preventDefault(); go('new'); }
});

function showLogin() {
  const input = h('input', { type: 'text', autofocus: true, required: true, placeholder: 'http://127.0.0.1:7420/#token=…' });
  app.replaceChildren(h('div', { className: 'login' }, h('h1', {}, t('需要访问令牌', 'A token is needed')),
    h('p', { className: 'dim' }, t('运行 narwhal url，打开它给出的完整链接；也可以把链接贴在这里。', 'Run "narwhal url" and open the full link, or paste it here.')),
    h('form', { onsubmit: (e) => { e.preventDefault(); localStorage.token = input.value.trim().replace(/^.*token=/, ''); location.reload(); } }, input, h('button', { className: 'btn p' }, t('进入', 'Continue')))));
}

// ---------- page ----------

const app = document.getElementById('app');
const offline = h('div', { className: 'offline', hidden: true });
const top_ = h('header', { id: 'top' });
const side = h('nav', { id: 'side' });
const head = h('header', { className: 'hd' });
const board = h('div', { className: 'list' });
const fresh = h('div', { className: 'new' }, h('h1', {}), start.box.el, start.ways, start.extra);
const panesRow = h('div', { className: 'panes' });
const work = h('div', { className: 'wk' }, panesRow);
const notice = h('div', { className: 'nil' });
const main = h('main', {}, offline, head, notice, board, fresh, work);
const shell = h('div', { className: 'shell', onclick: (e) => { if (e.target.closest('main')) shell.classList.remove('nav'); } }, top_, side, main);
app.append(shell);
applyTheme();
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', applyTheme);

// In the Windows app the page draws the title bar, and tells the program around
// it when that is dragged or a button is pressed.
const host = window.chrome?.webview ? (text) => window.chrome.webview.postMessage(text) : null;
let maximized = false;
if (host) {
  document.documentElement.classList.add('framed');
  window.narwhalWindow = (max) => { maximized = max; document.documentElement.classList.toggle('max', max); render(); };
  const grip = 5;
  const edge = (e) => (maximized ? '' : (e.clientY < grip ? 'top' : e.clientY >= innerHeight - grip ? 'bottom' : '') + (e.clientX < grip ? 'left' : e.clientX >= innerWidth - grip ? 'right' : ''));
  const shape = { top: 'ns', bottom: 'ns', left: 'ew', right: 'ew', topleft: 'nwse', bottomright: 'nwse', topright: 'nesw', bottomleft: 'nesw' };
  addEventListener('mousemove', (e) => { const at = e.buttons ? '' : edge(e); document.documentElement.style.cursor = at ? shape[at] + '-resize' : ''; document.documentElement.classList.toggle('grip', !!at); }, true);
  addEventListener('mousedown', (e) => {
    if (e.button) return;
    const at = edge(e);
    // Windows takes the mouse from here on, and nobody tells the page when it is released.
    const give = (text) => { pressing = false; if (skipped) render(); host(text); };
    if (at) { e.preventDefault(); e.stopPropagation(); give('edge:' + at); return; }
    if (e.target.closest('#top') && !e.target.closest('button, input, .menu')) { e.preventDefault(); give(e.detail === 2 ? 'max' : 'drag'); }
  }, true);
  // A file that is dropped here would replace the page.
  for (const type of ['dragover', 'drop']) addEventListener(type, (e) => { if (!e.target.closest?.('input, textarea')) e.preventDefault(); });
  // Links belong into the user's browser.
  addEventListener('click', (e) => { const a = e.target.closest?.('a[href]'); if (a && /^https?:/i.test(a.href) && !a.download && new URL(a.href).origin !== location.origin) { e.preventDefault(); host('open:' + a.href); } }, true);
  window.open = (url) => { host('open:' + url); return null; };
  // The menu of the web view offers to go back and to reload, which means nothing here.
  addEventListener('contextmenu', (e) => { if (!e.target.closest('input, textarea, .xterm, a[href]') && getSelection().isCollapsed) e.preventDefault(); });
  host('ready');
}

// ---------- what can be done with a conversation ----------

const editTask = (x, edit) => api('PATCH', `/tasks/${x.id}`, edit).then(async () => { state = await api('GET', '/state').catch(() => state); render(); });
let renaming = null; // the conversation whose name is being written

function archive(x, sure) {
  const open = [...x.list, ...x.copies].flatMap((w) => termsOf(w.id)).filter((y) => y.running && (y.agent === 'shell' || look(y) === 'blocked'));
  if (open.length && !sure) return dialog(t('归档这个对话？', 'Archive this conversation?'), [h('p', { style: 'margin:0' }, t('里面还有等你回答的 agent 或开着的终端，归档会结束它们。对话和文件都会保留。', 'An agent waits for your answer or a terminal is open. Archiving ends them. The conversation and its files stay.'))], t('归档', 'Archive'), async () => { archive(x, true); return true; });
  return act(null, async () => {
    await editTask(x, { archived: true });
    if (view.task === x.id) go('home');
    toast(t(`已归档“${x.name}”。`, `Archived “${x.name}”.`), false, [t('撤销', 'Undo'), () => act(null, () => editTask(x, { archived: false }))]);
  });
}

function taskMenu(e, x) {
  const w = x.list[0], archived = w?.archived, busy = [...x.list, ...x.copies].flatMap((w) => termsOf(w.id)).some((y) => y.agent !== 'shell' && look(y) === 'working');
  if (!w || w.main) return;
  menuAt(e, [
    ...(archived ? [] : [['edit', t('重命名', 'Rename'), () => { renaming = x.id; render(); side.querySelector('.rename')?.select(); }], ['pin', w.pinned ? t('取消置顶', 'Unpin') : t('置顶', 'Pin'), () => act(null, () => editTask(x, { pinned: !w.pinned }))]]),
    ['copy', t('复制标题', 'Copy the title'), () => act(null, () => navigator.clipboard.writeText(x.name), t('已复制', 'Copied'))],
    null,
    ...(busy ? [['stop', t('停止', 'Stop'), () => act(null, () => Promise.all(taskTerms(x).filter((y) => y.agent !== 'shell' && look(y) === 'working').map((y) => api('POST', `/terminals/${y.id}/interrupt`))))]] : []),
    archived ? ['box', t('取消归档', 'Put back'), () => act(null, () => editTask(x, { archived: false }))] : ['box', t('归档', 'Archive'), () => archive(x), busy ? t('还在工作，先停止', 'At work, stop it first') : ''],
    ['trash', t('删除…', 'Delete…'), () => removeTask(x), '', 'red'],
  ]);
}

function folderMenu(e, r) {
  menuAt(e, [
    ['plus', t('新对话', 'New conversation'), () => newIn(r.id)],
    ['copy', t('复制路径', 'Copy the path'), () => act(null, () => navigator.clipboard.writeText(r.path), t('已复制', 'Copied'))],
    ['gear', t('设置', 'Settings'), () => repoSettings(r)],
  ]);
}

// menuAt opens a menu at the pointer, or at the element for the keyboard.
function menuAt(e, items) {
  e.preventDefault();
  const at = e.currentTarget, box = at.getBoundingClientRect(), key = !e.clientX && !e.clientY;
  const x = key ? box.left + 24 : e.clientX, y = key ? box.bottom - 4 : e.clientY;
  const menu = popup(at, 'acts-menu', items.map((i) => (!i ? h('hr') : h('button', { type: 'button', role: 'menuitem', className: i[4] || '', disabled: !!i[3], title: i[3] || '', onclick: () => { menu.hidePopover(); i[2](); } }, icon(i[0]), h('span', { className: 'g1' }, i[1])))));
  menu.setAttribute('role', 'menu');
  const size = menu.getBoundingClientRect();
  Object.assign(menu.style, { left: Math.max(8, Math.min(x, innerWidth - size.width - 8)) + 'px', top: Math.max(8, Math.min(y, innerHeight - size.height - 8)) + 'px', bottom: 'auto' });
  const stops = () => [...menu.querySelectorAll('button:not(:disabled)')];
  menu.onkeydown = (k) => { const all = stops(), n = all.indexOf(document.activeElement); const to = { ArrowDown: n + 1, ArrowUp: n < 0 ? all.length - 1 : n - 1, Home: 0, End: all.length - 1 }[k.key]; if (to === undefined) return; k.preventDefault(); all[(to + all.length) % all.length].focus(); };
  if (key) stops()[0]?.focus();
}

function renderFrame() {
  const every = tasks(), list = every.filter((x) => !x.list[0]?.archived).sort((a, b) => !!a.list[0]?.pinned - !!b.list[0]?.pinned), away = every.filter((x) => x.list[0]?.archived).reverse();
  shell.classList.toggle('noside', localStorage.side === 'off');
  paint(top_, button('side', t('显示或隐藏侧栏', 'Show or hide the side bar'), () => { if (innerWidth <= 860) shell.classList.toggle('nav'); else { localStorage.side = localStorage.side === 'off' ? 'on' : 'off'; render(); } }), h('span', { className: 'brand' }, h('img', { src: 'icon.png', alt: '', width: 18, height: 18 }), h('b', {}, 'Narwhal')),
    h('button', { type: 'button', id: 'find', onclick: quickOpen }, icon('find'), h('span', { className: 'g1 el' }, t('查找对话或操作', 'Find a conversation or an action')), h('kbd', { className: 'x' }, isMac ? '⌘K' : 'Ctrl K')),
    button('sun', t('外观', 'Appearance'), (e) => menuOf(e.currentTarget, [...[['system', t('跟随系统', 'Same as the system')], ['light', t('浅色', 'Light')], ['dark', t('深色', 'Dark')]].map(([id, label]) => [(localStorage.theme || 'system') === id ? 'kept' : '', label, () => { localStorage.theme = id; applyTheme(); }]),
      ['', lang === 'zh' ? 'English' : '中文', () => { lang = localStorage.lang = lang === 'zh' ? 'en' : 'zh'; document.documentElement.lang = lang; render(); }]])),
    host ? h('span', { className: 'winb' }, ['min', 'max', 'close'].map((k) => h('button', { type: 'button', className: k, tabIndex: -1, title: { min: t('最小化', 'Minimise'), max: maximized ? t('还原', 'Restore') : t('最大化', 'Maximise'), close: t('关闭', 'Close') }[k], 'aria-label': { min: t('最小化', 'Minimise'), max: t('最大化', 'Maximise'), close: t('关闭', 'Close') }[k], onclick: () => host(k) }, icon(k === 'max' && maximized ? 'winr' : 'win' + k)))) : '');
  if (side.querySelector('.rename') === document.activeElement && renaming) return; // a name is being written
  const scroll = side.querySelector('.tree')?.scrollTop || 0;
  const needs = state.terminals.filter((x) => look(x) === 'blocked').length;
  const busy = state.terminals.filter((x) => x.agent !== 'shell' && look(x) === 'working').length;
  const row = (x) => {
    const terms = taskTerms(x), s = overall(terms), x0 = terms.findLast((y) => look(y) === s && !y.parent) || terms.find((y) => look(y) === s);
    const kept = x.list.some((w) => w.accepted) && s === 'done';
    const doing = !x0 ? '' : s === 'blocked' || s === 'error' ? x0.status.msg || stateText(x0) : s === 'working' ? x0.status.msg || t('正在处理', 'At work') : s === 'done' && x0.planning ? t('计划好了，等你同意', 'The plan waits for you') : x0.answer || stateText(x0);
    const crew = [...new Set([...x.list, ...x.copies].flatMap((w) => termsOf(w.id)).filter((y) => y.agent !== 'shell').map((y) => y.agent))];
    if (renaming === x.id) {
      const done = (save) => { if (renaming !== x.id) return; renaming = null; const name = input.value.trim(); if (save && name && name !== x.name) act(null, () => editTask(x, { name })); render(); };
      const input = h('input', { className: 'rename', value: x.name, maxLength: 60, 'aria-label': t('名称', 'Name'), onblur: () => done(true), onkeydown: (e) => { if (e.key === 'Enter' && !e.isComposing) done(true); if (e.key === 'Escape') done(false); } });
      return h('div', { className: 'it two', 'data-id': x.id }, mark(kept ? 'kept' : s), input);
    }
    return h('button', { type: 'button', oncontextmenu: (e) => taskMenu(e, x), style: `--n:${crew.length}`, className: 'it two' + (terms.some((y) => y.unread) ? ' unread' : ''), title: x.name, 'data-id': x.id, 'aria-current': view.task === x.id ? 'page' : null, onclick: () => openTask(x.id) }, mark(kept ? 'kept' : s),
      h('span', { className: 'el name' }, x.name), h('time', { className: 'dim' }, x.list[0]?.pinned ? icon('pin') : '', when(x.at)),
      h('span', { className: 'crew' }, crew.map((a) => agentIcon(a))), h('span', { className: 'el doing ' + (s === 'blocked' ? 'amb' : s === 'error' ? 'red' : 'dim') }, doing));
  };
  const loose = list.filter((x) => x.repo?.scratch).reverse();
  paint(side, h('div', { className: 'tree' },
    h('button', { type: 'button', className: 'it', 'aria-current': view.page === 'new' ? 'page' : null, onclick: () => go('new') }, icon('plus'), h('span', { className: 'g1' }, t('新对话', 'New conversation')), h('kbd', { className: 'x' }, 'N')),
    h('button', { type: 'button', className: 'it', 'aria-current': view.page === 'home' ? 'page' : null, onclick: () => go('home') }, icon('list'), h('span', { className: 'g1' }, t('总览', 'Overview')), needs ? h('span', { className: 'amb' }, needs) : ''),
    loose.length ? [h('div', { className: 'fd' }, icon('chat'), h('span', { className: 'g1' }, t('对话', 'Conversations')), button('plus', t('新对话，不用文件夹', 'New conversation without a folder'), () => newIn(SCRATCH))), loose.map(row)] : '',
    state.repos.filter((r) => !r.scratch).map((r) => [h('div', { className: 'fd', title: r.path, oncontextmenu: (e) => folderMenu(e, r) }, icon('fold'), h('span', { className: 'g1 el' }, r.name), button('gear', t(`${r.name} 的设置`, `Settings of ${r.name}`), () => repoSettings(r)), button('plus', t(`在 ${r.name} 里开始新对话`, `New conversation in ${r.name}`), () => newIn(r.id))),
      list.filter((x) => x.repo === r).reverse().map(row)]),
    h('button', { type: 'button', className: 'it addf', onclick: repoDialog }, icon('fold'), h('span', {}, t('添加文件夹', 'Add folder'))),
    away.length ? h('button', { type: 'button', className: 'it', 'aria-expanded': String(!!localStorage.away), onclick: () => { if (localStorage.away) delete localStorage.away; else localStorage.away = 1; render(); } }, icon('box'), h('span', { className: 'g1' }, t('已归档', 'Archived')), h('span', { className: 'dim' }, away.length)) : '', away.length && localStorage.away ? away.map(row) : ''),
  state.accounts?.length ? quota() : '', h('footer', {}, mark(online ? 'done' : 'error'), h('span', {}, online ? t('引擎在线', 'Engine online') : t('已断开', 'Offline')), h('span', { className: 'g1' }), h('span', {}, busy ? t(`${busy} 个在工作`, `${busy} at work`) : '')));
  side.querySelector('.tree').scrollTop = scroll;
}

// A button replaced between press and release never gets its click.
let pressing = false;
addEventListener('pointerdown', () => { pressing = true; }, true);
for (const type of ['pointerup', 'pointercancel']) addEventListener(type, () => setTimeout(() => { pressing = false; if (skipped) render(); }), true);
// Runs before the clicked button's own handler, which may want to render at once.
addEventListener('click', () => { pressing = false; }, true);
let skipped = false;
function render() {
  if (!state) return;
  skipped = pressing;
  if (pressing) return;
  offline.hidden = online;
  offline.textContent = t('和 Narwhal 断开了，正在重连…', 'Lost the connection to Narwhal, reconnecting…');
  if (view.page === 'task' && !task_()) Object.assign(view, { page: 'home', task: null });
  places.clear();
  for (const [key, talk] of talks) if (!wsOf(talk.ws) || talk.child && !state.terminals.some((x) => x.id === talk.child)) talks.delete(key);
  renderFrame();
  const waiting = state.preparing || state.prepError;
  notice.hidden = !waiting || view.page === 'task';
  notice.className = 'nil' + (state.prepError ? ' red' : '');
  notice.textContent = state.prepError ? t('Narwhal 需要 Git，但没能下载。请检查网络后重新打开，或自己安装 Git for Windows。', 'Narwhal needs Git, which could not be downloaded. Check your connection and open it again, or install Git for Windows yourself. ') + state.prepError : t('正在准备：第一次使用要下载 Git，约 60 MB，只需一次。', 'Getting ready: the first start downloads Git, about 60 MB. This happens only once.');
  board.hidden = view.page !== 'home';
  fresh.hidden = view.page !== 'new';
  work.hidden = view.page !== 'task';
  head.hidden = view.page === 'new';
  if (view.page === 'home') renderHome();
  if (view.page === 'new') { fresh.firstChild.textContent = t('想让它们做什么？', 'What should they do?'); start.draw(); }
  if (view.page === 'task') renderTask(task_());
  if (accountsBox) drawAccounts();
  syncPanes();
}

setInterval(() => { if (view.page === 'task' && state && !document.hidden) for (const m of members()) if (m.x && shown(m)) for (const [x, key] of [[m.x, m.key], ...crewOf(m.x).map(({ y }) => [y, y.id])]) if (look(x) === 'working') talks.get(key)?.load(); }, 1500);
addEventListener('focus', render);
document.documentElement.lang = lang;
if (localStorage.token) connect(); else showLogin();

