import { Terminal } from './vendor/xterm.mjs';
import { FitAddon } from './vendor/addon-fit.mjs';
import markdown from './markdown.js';
import makeGuide from './guide.js';
import { h, paint, keep, calm, fold, setFold, swapper, swap, Follow, Ghost } from './dom.js';

// ---------- small helpers ----------

let lang = localStorage.lang || (navigator.language.startsWith('zh') ? 'zh' : 'en');
const t = (zh, en) => (lang === 'zh' ? zh : en);
const isMac = /Mac|iPhone|iPad/.test(navigator.platform);

const css = (name) => getComputedStyle(document.documentElement).getPropertyValue(name).trim();

const svg = (body, cls = '') => { const el = h('span', { className: 'icon' + (cls && ' ' + cls), 'aria-hidden': 'true' }); el.innerHTML = `<svg viewBox="0 0 16 16">${body}</svg>`; return el; }; // only fixed drawings from below
const DRAWINGS = {
  side: '<rect x="2" y="3" width="12" height="10" rx="1.5"/><path d="M6 3v10"/>',
  panel: '<rect x="2" y="3" width="12" height="10" rx="1.5"/><path d="M10 3v10"/>',
  back: '<path d="M10 4 6 8l4 4"/>',
  undo: '<path d="M6 3 3 6l3 3M3 6h6.5a3.5 3.5 0 0 1 0 7H7"/>',
  github: '<path transform="translate(1.3 1.3) scale(.84)" stroke="none" fill="currentColor" d="M8 0c4.42 0 8 3.58 8 8a8.013 8.013 0 0 1-5.45 7.59c-.4.08-.55-.17-.55-.38 0-.27.01-1.13.01-2.2 0-.75-.25-1.23-.54-1.48 1.78-.2 3.65-.88 3.65-3.95 0-.88-.31-1.59-.82-2.15.08-.2.36-1.02-.08-2.12 0 0-.67-.22-2.2.82-.64-.18-1.32-.27-2-.27-.68 0-1.36.09-2 .27-1.53-1.03-2.2-.82-2.2-.82-.44 1.1-.16 1.92-.08 2.12-.51.56-.82 1.28-.82 2.15 0 3.06 1.86 3.75 3.64 3.95-.23.2-.44.55-.51 1.07-.46.21-1.61.55-2.33-.66-.15-.24-.6-.83-1.23-.82-.67.01-.27.38.01.53.34.19.73.9.82 1.13.16.45.68 1.31 2.69.94 0 .67.01 1.3.01 1.49 0 .21-.15.45-.55.38A7.995 7.995 0 0 1 0 8c0-4.42 3.58-8 8-8Z"/>',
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
  bell: '<path d="M4.500 11V7.200a3.500 3.500 0 0 1 7 0V11l1.200 1.300H3.300zM6.800 14h2.400"/>',
  layers: '<path d="m8 2.500 6 3-6 3-6-3zM2 8.300l6 3 6-3M2 11l6 3 6-3"/>',
  help: '<circle cx="8" cy="8" r="5.800"/><path d="M6.300 6.400a1.750 1.750 0 1 1 2.600 1.500c-.6.35-.9.7-.9 1.300M8 11.200v.01"/>',
  play: '<path d="m5.500 3.500 7 4.500-7 4.500z"/>',
  at: '<circle cx="8" cy="8" r="2.300"/><path d="M10.300 5.700v3.200a1.600 1.600 0 0 0 3.200 0V8a5.500 5.500 0 1 0-2.200 4.400"/>',
  phone: '<rect x="4.500" y="2" width="7" height="12" rx="1.500"/><path d="M7.200 11.900h1.600"/>',
  web: '<circle cx="8" cy="8" r="5.500"/><path d="M2.500 8h11M8 2.500c2 1.600 2.600 3.500 2.600 5.500S10 12 8 13.500C6 12 5.400 10 5.400 8S6 4.100 8 2.500z"/>',
  out: '<path d="M7 3.500H3.500v9h9V9M9.500 3h3.500v3.500M13 3 7.500 8.500"/>',
  pick: '<path d="m4.500 6.500 3.500 3.500 3.500-3.500"/>',
  fold: '<path d="M2 4h4l1.500 1.500H14v7H2z"/>',
  chat: '<path d="M2.500 3.500h11v7.500H7l-3 2.500V11H2.500z"/>',
  term: '<path d="m3.500 5 3 3-3 3M8 11.500h4.500"/>',
  more: '<path d="M3.500 8h.01M8 8h.01M12.500 8h.01" stroke-width="2.200"/>',
  trash: '<path d="M3 4.500h10M6.500 4.500v-2h3v2M4.500 4.500l.5 9h6l.5-9"/>',
  redo: '<path d="M13 8a5 5 0 1 1-1.500-3.570M11.800 1.900V4.700H9"/>',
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
  warn: '<path d="M8 2.800 14 13.200H2zM8 6.800v3M8 11.500v.01"/>',
  kept: '<path d="m4 8.500 2.700 2.500L12 5.500"/>',
  idle: '<circle cx="8" cy="8" r="5.500"/>',
  down1: '<path d="M8 3v9.500M4 9l4 3.500L12 9"/>',
  stopped: '<circle cx="8" cy="8" r="5.500"/><path d="M6.500 6v4m3-4v4"/>',
};
const icon = (name, cls) => svg(DRAWINGS[name], cls);
// The marks of the agents are characters of Microsoft's Codicons.
const AGENTS = { claude: 0xec82, codex: 0xec81, antigravity: 0xec10, gemini: 0xec10 };
const agentIcon = (id, s) => (AGENTS[id] ? h('span', { className: `icon who ${id} ${s || ''}`, 'aria-hidden': 'true' }, String.fromCodePoint(AGENTS[id])) : icon('term', 'who ' + (s || '')));
const button = (name, label, onclick, extra = {}) => h('button', { type: 'button', className: 'ib', title: label, 'aria-label': label, onclick, ...extra }, icon(name));

const THEMES = { dark: 'dark', light: 'light', system: 'light dark' };
function applyTheme() {
  document.documentElement.style.colorScheme = THEMES[localStorage.theme] || THEMES.dark;
  window.tengenApp?.theme();
  // Colours the title bar of the app window.
  document.querySelector('meta[name=theme-color]').content = getComputedStyle(top_).backgroundColor;
}

// What scrolls keeps room for its bar, and what stands below it does the same.
function measureBar() {
  const inner = h('div'), el = h('div', { style: 'position:absolute;visibility:hidden;width:60px;overflow:auto;scrollbar-gutter:stable;scrollbar-width:thin' }, inner);
  document.body.append(el);
  document.documentElement.style.setProperty('--sb', 60 - inner.getBoundingClientRect().width + 'px');
  el.remove();
}
measureBar();
addEventListener('resize', measureBar);

const toasts = h('div', { id: 'toasts', role: 'status' });
document.body.append(toasts);
const termLook = () => ({ background: css('--term'), foreground: css('--term-text'), cursor: css('--term-text'), selectionBackground: '#4a4a4a' });

function toast(text, bad, action) {
  const el = h('div', { className: 'toast' + (bad ? ' bad' : '') }, text, action ? h('button', { type: 'button', onclick: () => { el.remove(); action[1](); } }, action[0]) : '');
  // A modal dialog covers the page, so messages have to go inside it.
  (document.querySelector('dialog[open]') || document.body).append(toasts);
  while (toasts.children.length > 1) toasts.firstChild.remove(); // two at most, and the new one counts
  toasts.append(el);
  setTimeout(() => el.remove(), bad ? 9000 : action ? 8000 : 4000);
}
// ---------- talking to the daemon ----------

const fromHash = new URLSearchParams(location.hash.slice(1)).get('token');
let openFirst = new URLSearchParams(location.hash.slice(1)).get('open'); // a terminal
const whyBrowser = new URLSearchParams(location.hash.slice(1)).get('why'); // the app could not show its own window
if (fromHash) {
  localStorage.token = fromHash;
  history.replaceState(null, '', location.pathname);
}

async function api(method, path, body, signal) {
  const res = await fetch('/api' + path, {
    method, signal,
    headers: { Authorization: 'Bearer ' + (localStorage.token || '') },
    body: method === 'POST' || method === 'PATCH' || method === 'PUT' ? JSON.stringify(body || {}) : undefined,
  });
  const out = await res.json().catch(() => ({}));
  if (!res.ok) throw Object.assign(new Error(out.error || res.statusText), { status: res.status, code: out.code, detail: out.detail, repo: out.repo });
  return out;
}

// explain says in the language of the user what stands in the way of applying or
// undoing a result, and what helps.
function explain(s) {
  const known = [
    [/^the main checkout has uncommitted changes/, () => t('原来的文件夹里有还没提交的改动，先提交或暂存它们再试。', 'The original folder has changes that are not committed. Commit or stash them first.')],
    [/^the main checkout is on "(.*?)", switch it to "(.*?)" first/, (m) => t(`原来的文件夹现在在 ${m[1]} 分支，先切换到 ${m[2]} 再试。`, `The original folder is on ${m[1]}. Switch it to ${m[2]} first.`)],
    [/^the same places were changed since then: (.*)/, (m) => t(`之后这些文件的同一处又被改过，不能自动撤销：${m[1]}。可以让 AI 来处理。`, `These files were changed in the same places since then, so this cannot be undone by itself: ${m[1]}. An agent can do it.`)],
    [/^none of it is there any more/, () => t('这些改动已经不在项目里了。', 'None of it is in the project any more.')],
    [/^the history has changed since then/, () => t('采用之后，Git 历史被改写过，不能自动撤销。', 'The history was rewritten since then, so this cannot be undone by itself.')],
    [/^(the original files have|the folder has) changed in the same places/, () => t('任务开始后，项目里的同一处也被改过，所以没有采用。可以对 AI 说：“把最新的内容合进来，解决冲突，再检查一遍”。', 'The project was changed in the same places since this task began, so nothing was applied. Tell the agent: “Bring in the latest state, resolve the conflicts and check again.”')],
    [/^merge aborted, nothing changed/, () => t('任务开始后，项目里的同一处也被改过，所以没有采用。可以对 AI 说：“把最新的内容合进来，解决冲突，再检查一遍”。', 'The project was changed in the same places since this task began, so nothing was applied. Tell the agent: “Bring in the latest state, resolve the conflicts and check again.”')],
    [/^the address of the dashboard has to begin/, () => t('看板地址要以 http:// 或 https:// 开头，里面不要写口令。', 'The address has to begin with http:// or https:// and must not have the token in it.')],
    [/^the token of the dashboard is missing/, () => t('还没有填口令。', 'The token is missing.')],
    [/^the token of the dashboard has characters/, () => t('口令里有不能用的字符，检查是不是多复制了内容。', 'The token has characters that cannot be in it. Check what you copied.')],
    [/^this folder belongs to Tengen itself/, () => t('这是 Tengen 自己存数据的文件夹，请换一个。', 'Tengen keeps its own data in this folder. Choose another one.')],
    [/^this folder is inside of a repository/, () => t('这个文件夹在一个 Git 仓库里面，请换一个。', 'This folder is inside of a Git repository. Choose another one.')],
    [/^resolve the conflict markers in (.*) first/, (m) => t(`${m[1]} 里还有没解决的合并冲突，所以没有采用。让 AI 解决冲突再采用。`, `${m[1]} still has conflict markers from a merge, so nothing was applied. Let the agent resolve them first.`)],
    [/^the agent asks something else by now/, () => t('提示已经变了，看一眼现在的内容再选一次。', 'It asks something else by now. Look again, then answer.')],
    [/^the plan has changed meanwhile|^there is no plan to decide on/, () => t('分工已经变了，或者已经确认过。看一眼现在的内容。', 'The plan has changed, or it was decided on already. Look at it again.')],
    [/^the menu does not react/, () => t('它没有反应，请在命令行里回答这个提示。', 'It does not react. Answer this in the command line.')],
    [/^the agent waits for an answer first|^this helper waits for a permission/, () => t('它在等你回答，先处理那个提示。', 'It waits for your answer. Deal with that first.')],
    [/^it waits for the answer of its lead/, () => t('它在等负责人回答，稍后再压缩。', 'It waits for the answer of its lead. Try again later.')],
    [/^it still answers (another question like this|a question beside)/, () => t('它还在回答上一个“顺便问”，等它答完。', 'It still answers your last question on the side.')],
    [/^its context is being summarized/, () => t('正在压缩它的上下文，等一下再说。', 'Its context is being summarized. Wait a moment.')],
    [/^its conversation has not begun yet|^this agent stopped before its conversation began/, () => t('它还没开始说话，过一会儿再试。', 'Its conversation has not begun yet. Try again in a moment.')],
    [/^there was nothing to summarize/, () => t('内容还太少，不用压缩。', 'There is too little to summarize yet.')],
    [/^this version of (the agent|Codex)/, () => t('这个版本的命令行工具还不支持顺便问，请在“设置 → AI 工具”里更新。', 'This version of the command line tool cannot answer on the side. Update it in the settings.')],
    [/^it took too long$/, () => t('等了太久没有答完。', 'It took too long.')],
    [/^(stopped|the answer was closed)$/, () => t('没有答完就停了。', 'It was stopped before the answer.')],
    [/^it did not stop its work/, () => t('它没有停下手上的事，所以没压缩。', 'It did not pause its work, so nothing was summarized.')],
    [/^it is not known how the team was at that time/, () => t('没有存下团队当时的样子（旧版本里说的话，或文件太多），退不到那里。可以只让一个帮手重做。', 'How the team was at that time was not kept, because it was in an older version or there were too many files. You can still have one helper do its part again.')],
    [/^a helper still answers a question beside its work/, () => t('有帮手还在回答“顺便问”，等它答完。', 'A helper still answers a question on the side. Wait until it is done.')],
    [/^the conversation of (.*) is not there any more/, (m) => t(`${m[1]} 当时的对话记录已经被清理，退不到那里。`, `The record of what ${m[1]} said is gone, so the team cannot go back there.`)],
    [/^the conversation of (.*) could not go back/, (m) => t(`${m[1]} 没能退回对话，所以什么都没有改。正在做的已经停下，说一句“继续”就会接着做。`, `The conversation of ${m[1]} could not go back, so nothing has changed. Whoever was at work has stopped. Say “go on” to continue.`)],
    [/^it goes back to an earlier message/, () => t('正在退回，等一下。', 'It goes back right now. Wait a moment.')],
    [/^a check is still going on/, () => t('正在检查，等检查完再退回。', 'A check is still going on. Wait until it is done.')],
    [/^the agent is still at work, stop it first/, () => t('它还在干活，先停下它。', 'It is still at work. Stop it first.')],
    [/^something was applied since then/, () => t('这之后的改动已经采用，要先撤销采用。', 'Something was applied since then. Take that back first.')],
    [/^the files cannot go back/, () => t('文件退不了，只能退对话。再点一次“回到这里”。', 'The files cannot go back, only the conversation. Choose “Go back here” again.')],
    [/^this message is not in the conversation any more/, () => t('这个位置已经不在对话里了。', 'This is not in the conversation any more.')],
    [/^the earlier conversation is not there any more/, () => t('原来的对话记录已经被清理，恢复不了。', 'The record of the earlier conversation is gone, so it cannot come back.')],
    [/^there is nothing to bring back/, () => t('没有可以恢复的内容。', 'There is nothing to bring back.')],
    [/^the next message begins a new conversation here/, () => t('先在对话里说一句，它会从那里重新开始。', 'Say something in the conversation first. It begins anew with that.')],
    [/another program is using files of this conversation/, () => t('有文件正被别的程序占用。关掉打开了这些文件的程序再试，现在什么都没有变。', 'Another program holds files of this conversation. Close it and try again. Nothing has changed.')],
    [/^the lead is at work with its files/, () => t('负责人正在用这些文件干活，先停下它。', 'The lead is at work with these files. Stop it first.')],
    [/^the one it works for is at work with its files/, () => t('它的上级正在用这些文件干活，等上级停下再试。', 'The one it works for is at work with these files. Try again when that one rests.')],
    [/^it takes commands only when its present work is done/, () => t('它正在干活，等它做完手上的事再用命令。', 'It is at work. Use commands when it is done with that.')],
    [/^the lead waits for an answer first/, () => t('负责人在等你回答，先处理那个提示。', 'The lead waits for your answer. Deal with that first.')],
    [/^its own helpers have done more since then/, () => t('它自己的帮手之后又做过别的活，只能从它的第一件活开始重做。', 'Its own helpers have done more since then. Have it begin again from its first task.')],
    [/^it is not known how things were when this began/, () => t('没有存下它接这件活时的样子（旧版本里开始的，或文件太多），不能重做。可以直接告诉它要改什么。', 'How things were when this began was not kept, because it was in an older version or there were too many files. Tell it what to change instead.')],
    [/^the one it works for has handed over already/, () => t('它的上级已经交回结果了，请让上级重做。', 'The one it works for has handed over already. Have that one do its part again.')],
    [/^the lead has to resolve the conflict markers in (.*) first/, (m) => t(`负责人的 ${m[1]} 里还有没解决的合并冲突，等它解决了再试。`, `The lead has to resolve the conflicts in ${m[1]} first.`)],
    [/^its conversation could not|could not go back in its conversation/, () => t('它的命令行工具没能退回对话，什么都没有改。可以从它的第一件活开始重做，或直接告诉它要改什么。', 'Its command line tool could not go back in the conversation, so nothing has changed. Have it begin from its first task, or tell it what to change.')],
    [/^\d+ helpers are at work/, () => t('同时干活的帮手已经到上限，等一个做完再试。', 'As many helpers are at work as there can be. Wait until one is done.')],
    [/^an agent is still at work in this conversation/, () => t('还有 AI 在工作，先停止它。', 'An agent is still at work. Stop it first.')],
  ];
  for (const [re, say] of known) { const m = s.match(re); if (m) return say(m); }
  return s;
}
// syncWords says why nothing could be fetched, updated or uploaded, without the
// words of Git.
function syncWords(e) {
  const say = {
    offline: t('没连上，检查网络或代理。', 'Not reachable. Check the network or the proxy.'),
    timeout: t('等了太久没有回应，稍后再试。', 'No answer for too long. Try again later.'),
    login: t('需要登录。点“登录”，在弹出的窗口里完成。', 'You have to sign in. Click “Sign in” and use the window that comes up.'),
    nologin: t('这台电脑的 Git 不能打开登录窗口。安装 Git for Windows（git-scm.com）后重开 Tengen，再点“登录”。', 'Git on this computer cannot open a window to sign in. Install Git for Windows (git-scm.com), start Tengen again and click “Sign in”.'),
    key: t('这个仓库用 SSH 密钥连接，但密钥没有通过。检查密钥，或把仓库地址换成 https 开头的。', 'This repository uses an SSH key, which was not accepted. Check the key, or use an address that begins with https.'),
    denied: t('登录的账号没有权限写入这个仓库。换一个账号，或请仓库的主人给你权限。', 'The account you use may not write to this repository. Use another one, or ask its owner.'),
    protected: t('这个分支不让直接上传。请点“先放到新分支”，再去 GitHub 上合并。', 'This branch does not take uploads directly. Use “To a new branch” and merge it on GitHub.'),
    big: t('里面有超过 100 MB 的文件，GitHub 不收，所以没有上传。放到新分支也一样，要先把它从提交里去掉。', 'It has a file of more than 100 MB, which GitHub does not take. A new branch does not help: the file has to go from the commits first.'),
    secret: t('GitHub 在里面发现了密码或密钥，拦下了这次上传。放到新分支也一样，要先把它从提交里去掉。如果它曾经公开过，请换一个新的。', 'GitHub has found a password or a key in it and stopped this. A new branch does not help: it has to go from the commits first. If it was ever public, get a new one.'),
    gone: t(`GitHub 上已经没有这个分支了${e.detail ? `，现在的主分支是 ${e.detail}` : ''}。`, `This branch is not on GitHub any more${e.detail ? `. The main one is ${e.detail} now` : ''}.`),
    nobase: t(`电脑上原来的分支不见了${e.detail ? `，现在的分支是 ${e.detail}` : ''}。`, `The branch that was used on this computer is gone${e.detail ? `. It is on ${e.detail} now` : ''}.`),
    who: t('Git 还不知道你的名字和邮箱。', 'Git does not know your name and email address yet.'),
    empty: t('这个仓库还是空的，里面没有任何提交。', 'This repository is empty. There is no commit in it yet.'),
    missing: t('找不到这个仓库。可能改了名、被删了，或你没有权限看它。', 'This repository was not found. It may be renamed or gone, or you may not see it.'),
    behind: t('刚刚有人上传了新的内容，这次没有上传。请再看一下最新情况。', 'Somebody has just uploaded something, so this was not. Look at the newest state.'),
    both: t('你的电脑和 GitHub 上都有新的提交，不能直接合在一起。', 'Both your computer and GitHub have new commits, so they cannot simply be put together.'),
    dirty: t('文件夹里有还没提交的修改，没有更新，免得动到它们。', 'The folder has changes that are not committed, so nothing was updated.'),
    covers: t('更新会盖掉你自己的文件，所以没有更新：', 'This would overwrite files of your own, so nothing was updated: ') + (e.detail || ''),
    elsewhere: t('这个分支正开在另一个文件夹里，请在那里更新。', 'This branch is open in another folder. Update it there.'),
    merging: t('文件夹里有做到一半的合并，先完成或取消它。', 'A merge in this folder is not finished. Finish or cancel it first.'),
    parts: t('这次更新里有子模块或大文件（LFS），请自己用 Git 更新。', 'This has submodules or large files (LFS). Please update it with Git yourself.'),
    busy: t('有 AI 正直接在原文件夹里工作，等它停下再更新。', 'An agent works in the original folder. Wait until it is done.'),
    full: t('磁盘空间不够，没有下载。清理后再试，或在“设置 → 仓库”里换一个下载位置。', 'The disk is full, so nothing was downloaded. Make room, or choose another folder under “Settings → Repositories”.'),
    names: t('这个仓库里有这台电脑不支持的文件名，没有下载。', 'This repository has file names that do not work on this computer, so it was not downloaded.'),
    address: t('这不是仓库的地址。可以粘贴 GitHub 上的网页链接，或写成“主人/仓库名”。', 'This is not the address of a repository. Paste a link from GitHub, or write owner/name.'),
    limited: t('GitHub 说问得太频繁了，过一会儿再试。', 'GitHub was asked too often. Try again later.'),
    twice: t('登录窗口已经打开了，请先在那里完成。', 'A window to sign in is open already. Finish there first.'),
    changed: t('内容刚刚有变化，请再看一眼再上传。', 'This has just changed. Look at it once more before you upload it.'),
  }[e.code];
  return say || t('没有成功。', 'This did not work.') + (e.detail ? ' ' + e.detail.split('\n').pop().slice(0, 200) : '');
}

// asksFirst tells whether the user has kept a command for themselves.
const asksFirst = (repo, text) => { const bare = (s) => s.toLowerCase().replace(/['"‘’“”]/g, '').split(/\s+/).filter(Boolean).join(' '), all = bare(text || ''); return (repo?.ask || '').split('\n').map(bare).some((l) => l && all.includes(l)); };

// act runs a request behind a button: no double clicks, errors become toasts.
async function act(button, work, doneText) {
  if (button) button.disabled = true;
  try {
    const out = await work();
    if (doneText) toast(doneText);
    return out ?? true;
  } catch (e) {
    if (e.code === 'who' && await askWho()) return act(button, work, doneText);
    toast((e.repo ? e.repo + t('：', ': ') : '') + (e.code ? syncWords(e) : explain(e.message)), true);
    return null;
  } finally {
    if (button) button.disabled = false;
  }
}

// askWho asks once for what git writes into every commit.
const askWho = () => new Promise((done) => {
  const name = h('input', { required: true, autocomplete: 'name' }), mail = h('input', { inputMode: 'email', required: true, autocomplete: 'email' });
  let ok = false;
  dialog(t('你叫什么？', 'Who are you?'), [h('p', { className: 'dim', style: 'margin:0' }, t('Git 会把名字和邮箱写进每次提交，上传后别人也看得到。只用填一次。', 'Git writes a name and an email address into every commit. Others see them after an upload. You are asked only once.')),
    field(t('名字', 'Name'), name), field(t('邮箱', 'Email'), mail, t('不想公开邮箱，可以用 GitHub 给你的 noreply 地址（GitHub 设置 → Emails）。', 'To keep yours private, use the noreply address that GitHub gives you (GitHub settings → Emails).'))],
  t('保存并继续', 'Save and go on'), async (b) => { ok = !!await act(b, () => api('PUT', '/who', { name: name.value, email: mail.value })); return ok; }).addEventListener('close', () => done(ok));
});

function socket(path) {
  const ws = new WebSocket(location.origin.replace(/^http/, 'ws') + '/api' + path, ['tengen', 'auth.' + localStorage.token]);
  ws.binaryType = 'arraybuffer';
  return ws;
}
// explainBrowser says why there is the title bar of a browser window.
function explainBrowser() {
  const missing = /not installed/.test(whyBrowser), get = 'https://developer.microsoft.com/microsoft-edge/webview2/';
  dialog(t('这次用 Edge 的窗口显示', 'Shown in a window of Edge this time'), [
    h('p', {}, missing ? t('电脑上没有 WebView2，所以窗口上方会有系统的标题栏。装好后重新打开 Tengen，就会换成它自己的窗口。', 'WebView2 is not installed, so the window has the title bar of the system. Install it and open Tengen again to get its own window.') : t('Tengen 自己的窗口没能启动，所以上方会有系统的标题栏。功能不受影响。', 'The own window of Tengen did not start, so there is the title bar of the system. Everything works as usual.')),
    missing ? '' : h('code', { className: 'why1' }, whyBrowser),
    h('p', { className: 'dim' }, missing ? h('a', { href: get, target: '_blank', rel: 'noreferrer' }, t('到微软网站下载 WebView2（选“常青版引导程序”）', 'Get WebView2 from Microsoft (the Evergreen Bootstrapper)')) : t('反馈问题时，请把上面这行原因一起发来。', 'Please include the line above when you report this.'))], '', null);
}
// ---------- state ----------

let state = null;
let online = false;
let retry = 500;

// What the window shows. A task is one conversation, several side by side, or a
// lead with its helpers. face is how conversations are shown; panel is what is
// open next to a single one: the agent's own command line, the files, or a page.
// For a team it is part: who works when, with a helper below, or the same.
const view = {
  page: 'home', task: null, sel: null, solo: null, face: 'chat', // of conversations side by side
  panel: localStorage.panel ?? '', wide: false, over: false, // next to a single one; over is for a narrow window, where it covers the conversation
  part: 'flow', inner: 'chat', fold: false, // next to the lead of a team
};

function connect() {
  const ws = socket('/events');
  ws.onmessage = (e) => {
    const before = state;
    state = JSON.parse(e.data);
    online = true;
    retry = 500;
    announce(before);
    if (openFirst) { showTerminal(openFirst); openFirst = null; }
    render();
    if (!before && whyBrowser) explainBrowser();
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
    if (w.main && !termsOf(w.id).length || w.with) continue; // the last are other repositories of a conversation, see placesOf
    const id = taskIdOf(w);
    if (!all.has(id)) all.set(id, { id, name: w.main ? (repoOf(w)?.folder ? t('原文件夹', 'Original folder') : t('主仓库', 'Main checkout')) : w.name, repo: state.repos.find((r) => r.id === w.repoId), list: [], copies: [], at: w.createdAt });
    // The copies of helpers belong to the result of their lead.
    if (!w.parent) all.get(id).list.push(w);
    else all.get(id).copies.push(w);
  }
  return [...all.values()];
}
// A conversation can be about several repositories. Each has a copy, the first is
// where the agent runs.
const placesOf = (w) => [w, ...state.workspaces.filter((y) => y.with === w.id)];
const reposOf = (x) => [...new Set(x.list.flatMap(placesOf).map(repoOf))].filter((r) => r && !r.scratch);
const taskOf = (id) => tasks().find((x) => x.id === id);
// What a helper made or failed at is for its lead; only its work and its questions count here.
const taskTerms = (task) => [...task.list, ...task.copies].flatMap((w) => termsOf(w.id)).filter((x) => !x.parent || ['blocked', 'working'].includes(look(x)));
const wsOf = (id) => state.workspaces.find((w) => w.id === id);
const termsOf = (id) => state.terminals.filter((x) => x.workspaceId === id);
// Agents called by another agent of the same workspace, since its conversation began.
// Agents called by another agent, since its conversation began.
// crewOf lists everyone below a lead, also the helpers of helpers, with how deep they are.
const crewOf = (x, depth = 0) => helpersOf(x).flatMap((y) => [{ y, depth }, ...crewOf(y, depth + 1)]);
const helpersOf = (x) => state.terminals.filter((y) => y.parent === x.id && (x.team?.length || ms(y.createdAt) >= ms(x.createdAt))); // a new lead takes over older ones
// Whoever leads the conversation of a workspace now: the last one that joined.
const leadOf = (id) => { const l = termsOf(id); return l.findLast((y) => y.agent !== 'shell' && !y.parent) || l.find((y) => !y.parent); };
const repoOf = (w) => state.repos.find((r) => r.id === w.repoId);
// Where an applied result goes: a branch, or the folder itself.
const goal = (w) => (repoOf(w)?.folder ? t('原文件夹', 'the folder') : w.base);
const agentName = (id) => (id === 'shell' ? t('终端', 'Shell') : id === 'gemini' ? 'Gemini CLI' : state.agents.find((a) => a.id === id)?.name || id);
// A delegated agent is stopped once it has answered.
// While the lead decides on a permission, nobody waits for the user.
const look = (x) => (x.judge === 'lead' ? 'working' : x.running || x.exitCode != null ? x.status.state : x.failed ? 'error' : x.answer && !x.unfinished ? 'done' : 'stopped');
// slow says what is known about one that works but does not get on.
const slow = (x) => (!x.stuck || look(x) !== 'working' ? '' : x.stuck.times ? t(`连续 ${x.stuck.times} 次做同一件事`, `Did the same ${x.stuck.times} times`) : t(`${Math.max(1, Math.floor((Date.now() - ms(x.stuck.since)) / 60000))} 分钟没有新进展`, `Nothing new for ${Math.max(1, Math.floor((Date.now() - ms(x.stuck.since)) / 60000))} min`)) + (x.stuck?.on && look(x) === 'working' ? (lang === 'zh' ? '：' : ': ') + x.stuck.on : '');
const rank = { blocked: 5, error: 4, working: 3, done: 2, idle: 1, stopped: 0 };
const overall = (list) => list.map(look).sort((a, b) => rank[b] - rank[a])[0] || 'stopped';
const mark = (s, label, agent = '') => { const el = s === 'working' ? h('span', { className: 'stones ' + agent, 'aria-hidden': 'true' }, [0, 1, 2, 3].map((i) => h('i', { style: `--i:${i}` }))) : icon(s, 's ' + s); if (label) { el.removeAttribute('aria-hidden'); el.setAttribute('role', 'img'); el.setAttribute('aria-label', label); el.title = label; } return el; };
// Times come with different offsets, so they are compared as numbers only.
const ms = (iso) => (iso ? new Date(iso).getTime() : 0);
const clock = (iso) => new Date(iso).toLocaleTimeString(lang === 'zh' ? 'zh-CN' : 'en-US', { hour: '2-digit', minute: '2-digit', hour12: false });

function stateText(x) {
  const s = look(x);
  if (x.judge === 'lead') return t('等负责人批准', 'Waits for the lead to approve');
  if (s === 'done' && !x.parent && x.team?.length && crewOf(x).some(({ y }) => ['working', 'blocked'].includes(look(y)))) return t('等帮手做完', 'Waits for its helpers');
  if (s === 'blocked') {
    return { permission: t('等你批准', 'Needs approval'), question: t('有问题问你', 'Has a question'), auth: t('需要登录', 'Needs sign-in'), plan: t('等你确认分工', 'Has a plan for you'), setup: t('需要登录或确认', 'Needs sign-in or a confirmation') }[x.status.kind] || t('需要你', 'Needs you');
  }
  return {
    working: t('正在工作', 'Working'), done: t('已完成', 'Done'), error: t('出错', 'Error'),
    idle: t('空闲', 'Idle'), stopped: t('已停止', 'Stopped'),
  }[s];
}
// saidBy is what an agent reports about its state, for people.
const saidBy = (x) => (/^permission prompt$/i.test(x.status.msg || '') ? '' : plain((x.status.msg || '').replace(/^approve [\w-]+: /i, '')));
const began = (x) => (ms(x.startedAt) > ms(x.createdAt) ? x.startedAt : x.createdAt);
function span(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return t(`${s} 秒`, `${s}s`);
  const m = Math.floor(s / 60);
  return m < 60 ? t(`${m} 分 ${s % 60} 秒`, `${m}m ${s % 60}s`) : t(`${Math.floor(m / 60)} 小时 ${m % 60} 分`, `${Math.floor(m / 60)}h ${m % 60}m`);
}
// All of them move together, however often they are drawn again.
addEventListener('animationstart', (e) => { if (e.animationName === 'stones') for (const a of e.target.getAnimations()) a.startTime = 0; }, true);
const timer = (iso) => h('time', { 'data-since': iso }, span(Date.now() - new Date(iso)));
setInterval(() => { for (const el of document.querySelectorAll('[data-since]')) el.textContent = span(Date.now() - new Date(el.dataset.since)); for (const el of document.querySelectorAll('[data-from]')) el.style.setProperty('--now', (Date.now() - el.dataset.from) / 1000 + 1); }, 1000);
function when(iso) {
  const d = new Date(iso), days = Math.floor((new Date().setHours(0, 0, 0, 0) - new Date(d).setHours(0, 0, 0, 0)) / 864e5);
  return days < 1 ? clock(iso) : days === 1 ? t('昨天', 'Yesterday') : d.toLocaleDateString(lang === 'zh' ? 'zh-CN' : 'en-US', { month: 'short', day: 'numeric' });
}
const canPlan = (id) => !!state.agents.find((a) => a.id === id)?.canPlan;
const modelLabel = (agent, model) => state.agents.find((a) => a.id === agent)?.models?.find((m) => m.id === model)?.name || model;
// usualModel is what an agent uses when none is chosen, as far as it is known.
// modelOf is the model of a helper in a few letters, also if it is the usual one.
const modelOf = (y) => modelLabel(y.agent, y.model) || usualModel(y.agent) || t('默认型号', 'default model');
const usualModel = (agent) => { const id = state.agents.find((a) => a.id === agent)?.default; return id ? modelLabel(agent, id) : ''; };
const modelName = (agent, model) => { const usual = usualModel(agent); return agentName(agent) + ' · ' + (modelLabel(agent, model) || (usual ? t(`默认（${usual}）`, `default (${usual})`) : t('默认型号', 'default model'))); };

function announce(before) {
  const unread = state.terminals.filter((x) => x.unread);
  document.title = (unread.length ? `(${unread.length}) ` : '') + 'Tengen';
  const mode = notifyMode();
  // What has been dealt with elsewhere needs no notification any more.
  if (host && before) for (const x of before.terminals) if (x.unread && !state.terminals.some((y) => y.id === x.id && y.unread)) host('seen:' + x.id);
  if (!before || mode === 'off' || !host && ('Notification' in window ? Notification.permission : '') !== 'granted') return;
  const old = new Map(before.terminals.map((x) => [x.id, x]));
  for (const x of unread) {
    const was = old.get(x.id);
    if ((was?.unread && look(was) === look(x) && !was.stuck === !x.stuck) || x.judge === 'lead' || isVisible(x.id) || mode === 'wait' && !['blocked', 'error'].includes(look(x)) && !x.stuck) continue;
    const w = wsOf(x.workspaceId);
    const late = slow(x);
    notify(x.id, `${late ? t('很久没有动静', 'No progress') : x.limit ? t('额度用完了', 'Plan used up') : stateText(x)} · ${w?.name || ''}`, late || (look(x) === 'done' ? x.answer : saidBy(x)) || agentName(x.agent));
  }
}
// Notifications: all, only when something waits for the user, or none. The
// Windows app shows them itself, also when its window is closed.
const notifyMode = () => localStorage.notify || 'all';
function notify(id, title, body) {
  if (host) return host('note:' + JSON.stringify({ id, title, body: String(body).slice(0, 300) }));
  const n = new Notification(title, { body, tag: id });
  n.onclick = () => { window.focus(); if (id) showTerminal(id); };
}
const tellNotify = () => host?.('notify:' + JSON.stringify({ mode: notifyMode(), lang }));
// showTerminal opens the conversation of a terminal.
function showTerminal(id) {
  const x = state?.terminals.find((y) => y.id === id), w = x && wsOf(x.workspaceId);
  if (!w) return;
  openTask(taskIdOf(w));
  if (x.parent && !narrow()) openHelper(id); // what it asks stands beside the lead
}
window.tengenOpen = showTerminal;
window.tengenMuted = () => toast(t('Windows 里关掉了 Tengen 的通知。', 'Notifications of Tengen are switched off in Windows.'), true, [t('去打开', 'Settings'), () => host('settings')]);
function notifyPart(box) {
  const blocked = !host && (!('Notification' in window) || Notification.permission === 'denied');
  const pick = (mode, label, hint) => h('label', { className: 'check nw1' }, h('input', { type: 'radio', name: 'notify', checked: notifyMode() === mode, onchange: () => { localStorage.notify = mode; tellNotify(); ask(); } }), h('span', {}, h('b', {}, label), h('span', { className: 'dim' }, hint)));
  const ask = () => { if (!host && notifyMode() !== 'off' && 'Notification' in window && Notification.permission === 'default') Notification.requestPermission(); };
  box.className = 'part1';
  box.append(
    h('div', { className: 'nws' }, pick('all', t('全部', 'All'), t('做完、出错、要你处理时都通知', 'When something is done, fails or needs you')), pick('wait', t('只在要我处理时', 'Only when I am needed'), t('等你批准、回答，或出错时', 'When it waits for you, or fails')), pick('off', t('关闭', 'None'), t('只看左侧铃铛上的数字', 'Only the number on the bell'))),
    h('p', { className: 'dim' }, host ? t('先弹出横幅，再留在 Windows 的通知中心，看过对话后自动清掉。你正在看的对话不会通知。关掉窗口、让 AI 在后台继续时，Tengen 会留在右下角的托盘里，有消息照样通知。', 'A banner comes up, and the notification stays in the notification centre of Windows until you have seen the conversation. The one you are looking at does not notify. When you close the window and let the agents go on, Tengen stays next to the clock and still tells you.')
      : blocked ? t('浏览器不允许这个页面发通知。请点地址栏左边的图标，把通知改为允许。', 'The browser does not allow notifications here. Click the icon left of the address and allow them.') : t('你正在看的对话不会通知。页面要开着才能通知。', 'The conversation you are looking at does not notify. The page has to stay open.')),
    h('div', { className: 'ops' }, h('button', { type: 'button', className: 'btn', disabled: blocked, onclick: async () => { if (!host && Notification.permission !== 'granted' && await Notification.requestPermission() !== 'granted') return toast(t('没有得到浏览器的允许', 'The browser did not allow it'), true); notify('', t('通知正常', 'Notifications work'), t('以后有消息会像这样提醒你。', 'This is how you will hear of news.')); } }, t('发一条试试', 'Send one to try'))));
}
const isVisible = (id) => document.hasFocus() && view.page === 'task' && members().some((m) => m.x && shown(m) && (m.x.id === id || talks.get(m.key)?.flow.shows === id));

function go(page, task) {
  Object.assign(view, { page, task: task || null, sel: null, solo: null, part: 'flow', inner: 'chat', over: false });
  settingsBox?.close();
  if (page === 'new') setTimeout(() => start.box.focus());
  shell.classList.remove('nav');
  render();
}
const openTask = (id) => go('task', id);
function setPanel(id) {
  view.over = !!id && narrow();
  if (crewed(task_())) {
    if (id) Object.assign(view, id === 'cli' ? { part: 'flow', sel: members()[0]?.x?.id } : { part: id });
    if (!narrow()) localStorage.crew = id ? 'on' : 'off';
    return render();
  }
  if (id) { view.panel = id; localStorage.lastPanel = id; } else if (!narrow()) view.panel = '';
  view.wide = !!id && view.wide;
  if (!narrow()) localStorage.panel = view.panel;
  render();
}
// panelOn tells whether the page shows more than the conversation.
const panelOn = () => (narrow() ? view.over : crewed(task_()) ? localStorage.crew !== 'off' : !!view.panel);
// openHelper shows the conversation of a helper beside that of its lead.
function openHelper(id, inner = 'chat') {
  Object.assign(view, { sel: id, inner, part: 'flow', over: narrow() });
  if (!narrow() && localStorage.crew === 'off') delete localStorage.crew;
  render();
}

// ---------- terminals ----------

const panes = new Map();

function markSeen(id) {
  const x = state?.terminals.find((y) => y.id === id);
  if (!x?.unread) return;
  x.unread = false; // the next state confirms it
  host?.('seen:' + id);
  api('POST', `/terminals/${id}/seen`).catch(() => {});
}

// refitAll fits the command lines to the window once it has its new size.
let refitting = 0;
function refitAll() {
  clearTimeout(refitting);
  refitting = setTimeout(() => requestAnimationFrame(() => { for (const pane of panes.values()) pane.refit(); }), 80);
}
let wasDrawer = innerWidth <= 1000;
addEventListener('resize', () => {
  refitAll();
  if (wasDrawer !== drawer()) { wasDrawer = drawer(); shell.classList.remove('nav'); render(); }
});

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
      const canResume = !x.until && x.sessionId && (x.answer || x.unfinished || x.failed || !READABLE.includes(x.agent)) && state.agents.find((a) => a.id === x.agent)?.canResume;
      const restart = (resume) => (e) => act(e.currentTarget, () => api('POST', `/terminals/${x.id}/restart`, { resume }));
      const over = x.fresh || x.until, label = over ? t('已退回。在对话里说下一句，它会从那里开始。', 'It went back. It goes on with what you say next in the conversation.') : x.parent && x.answer && !x.failed && !x.unfinished ? t('它已交回结果。', 'It has handed in its result.') : x.exitCode == null && wsOf(x.workspaceId)?.back ? t('这个终端已停止。', 'This terminal has stopped.') : x.exitCode == null ? t('Tengen 重启后，这个终端已停止。', 'This terminal stopped when Tengen restarted.')
        : t(`进程已退出（代码 ${x.exitCode}）。`, `The process exited (code ${x.exitCode}).`);
      paint(this.bar, h('span', { className: 'g1' }, label),
        canResume ? h('button', { className: 'btn p', onclick: restart(true) }, t('继续对话', 'Resume conversation')) : '',
        over ? '' : h('button', { className: 'btn', onclick: restart(false) }, t('重新开始', 'Start over')));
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

// fileList shows what came out of the work. Many files are one line that can be
// opened; only those that people look at, such as a page, stand below it.
const RESULTS = /\.(html?|pdf|png|jpe?g|gif|webp|svg|csv|xlsx?|docx?|pptx?)$/i;
function fileList(files, onpick, mind, rows, ...tools) {
  const several = new Set(files.map((f) => f.ws)).size > 1;
  const row = (f) => h('li', {},
    h('button', { type: 'button', disabled: f.status === 'deleted', title: f.path, onclick: () => onpick(f) }, icon('file'), h('span', { className: 'g1 el' }, several ? h('span', { className: 'dim' }, placeOf(repoOf(wsOf(f.ws) || {})) + '/') : '', f.path), h('span', { className: 'dim' }, FILE_STATES()[f.status])),
    f.status === 'deleted' ? '' : button('down', t(`下载 ${f.path}`, `Download ${f.path}`), (e) => act(e.currentTarget, async () => save(await fetchFile(f.ws, f.path), f.path.split('/').pop()))));
  const many = files.length > 4, list = h('ul', {}), first = files.filter((f) => f.status !== 'deleted' && RESULTS.test(f.path)).sort((a, b) => (b.status === 'added') - (a.status === 'added')).slice(0, 2);
  const words = [h('span', {}, t(`改了 ${files.length} 个文件`, `${files.length} file${files.length > 1 ? 's' : ''} changed`))];
  const head = many ? h('button', { type: 'button', className: 'sum2', onclick: () => { mind.filesOpen = !mind.filesOpen; draw(); } }, icon('chev'), words) : h('div', { className: 'sum2' }, words);
  const draw = () => { if (many) head.setAttribute('aria-expanded', String(!!mind.filesOpen)); list.className = many && mind.filesOpen ? 'all' : ''; list.replaceChildren(...(!many || mind.filesOpen ? files : first).map(row)); };
  draw();
  return h('div', { className: 'fl' }, h('header', {}, head, h('span', { className: 'g1' }), tools), rows ? h('div', { className: 'rrs' }, rows) : '', list);
}
const FILE_STATES = () => ({ added: t('新增', 'new'), deleted: t('已删除', 'deleted'), renamed: t('改名', 'renamed'), modified: t('修改', 'changed') });

// addresses finds the local servers that agents have mentioned.
const LOCAL = /https?:\/\/(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1?\]):\d{2,5}(?:\/[^\s)"'`<>\]，。；、（）]*)?/g;
function addresses(turns) {
  const out = new Set();
  for (const y of (turns || []).slice(-12)) for (const s of [y.answer, ...(y.steps || []).map((p) => p.text)]) for (const m of String(s || '').match(LOCAL) || []) { const u = webAddress(m); if (u && new URL(u).port !== location.port) out.add(u); }
  return [...out].slice(-4);
}
// webAddress understands what people type: a port, an address, a file.
function webAddress(s) {
  s = s.trim();
  if (/^:?\d{2,5}(\/.*)?$/.test(s)) s = 'http://localhost:' + s.replace(/^:/, '');
  else if (/^(localhost|127\.0\.0\.1|\[::1\])([:/]|$)/i.test(s)) s = 'http://' + s;
  else if (!/^https?:\/\//i.test(s) && /^[\w-]+(\.[\w-]+)*\.(com|org|net|io|dev|app|cn|sg|ai|co|edu|gov)([:/]|$)/i.test(s)) s = 'https://' + s;
  try { const u = new URL(s); if (!/^https?:$/.test(u.protocol)) return ''; if (/^(0\.0\.0\.0|\[::\])$/.test(u.hostname)) u.hostname = 'localhost'; return u.href; } catch { return ''; }
}

// Browser shows the files an agent made, and pages: those among the files, with
// their scripts, and those of a server that runs on this computer.
class Browser {
  constructor(ws) {
    this.ws = ws;
    this.bar = h('div', { className: 'fb', role: 'tablist' });
    this.address = h('input', { type: 'text', spellcheck: false, autocomplete: 'off', onkeydown: (e) => { if (e.key === 'Enter' && !e.isComposing) { e.preventDefault(); this.visit(this.address.value); } }, onfocus: () => this.address.select() });
    this.nav = h('div', { className: 'nav1' }, this.tools = h('span', { className: 'navt' }), this.address, this.more = h('span', { className: 'navt' }));
    this.body = h('div', { className: 'bd pvw' });
    this.el = h('div', { className: 'face' }, this.bar, this.nav, this.body);
    this.visited = []; // pages that were opened by hand
  }
  // at goes to the files of another repository.
  at(ws) { if (ws !== this.ws) Object.assign(this, { ws, site: null, path: '', key: '' }); }
  visit(text) {
    const url = webAddress(text);
    if (url) { this.visited = [url, ...this.visited.filter((u) => u !== url)].slice(0, 4); this.open(url); } else if (text.trim()) { this.asked = true; this.open(text.trim().replace(/^[./\\]+/, '').replaceAll('\\', '/')); }
  }
  open(path) { this.path = path; this.key = ''; this.address.blur(); render(); }
  get web() { return /^https?:/.test(this.path || ''); }
  get page() { return this.web || /\.html?([?#].*)?$/i.test(this.path || ''); }
  show(files, turns) {
    const list = files.filter((f) => f.status !== 'deleted'), sites = [...new Set([...addresses(turns), ...this.visited])];
    if (!this.path || !this.web && !this.asked && !list.some((f) => f.path === this.path)) this.path = (list.find((f) => /\.html?$/i.test(f.path)) || list.find((f) => /\.md$/i.test(f.path)) || list[0])?.path || sites[0];
    const looks = list.filter((f) => RESULTS.test(f.path)); // the others are among the files
    const tab = (path, label, ic) => h('button', { type: 'button', className: 'f', role: 'tab', 'aria-selected': String(path === this.path), title: path, onclick: () => this.open(path) }, ic ? icon(ic) : '', label);
    paint(this.bar, sites.map((u) => tab(u, u.replace(/^https?:\/\//, '').replace(/\/$/, ''), 'web')), looks.map((f) => tab(f.path, f.path.split('/').pop())));
    this.bar.hidden = sites.length + looks.length < 2;
    this.address.placeholder = t('输入网址、端口号或文件名，例如 localhost:3000', 'An address, a port or a file, such as localhost:3000');
    this.address.setAttribute('aria-label', t('地址', 'Address'));
    if (document.activeElement !== this.address) this.address.value = this.path || '';
    paint(this.tools, button('again', t('重新载入', 'Reload'), () => { this.key = ''; render(); }, { disabled: !this.path }));
    paint(this.more, this.page ? button('out', t('在浏览器里打开', 'Open in your browser'), () => act(null, async () => { window.open(await this.where(), '_blank', 'noopener'); })) : '',
      this.path && !this.web ? button('down', t('下载', 'Download'), (e) => act(e.currentTarget, async () => save(await fetchFile(this.ws, this.path), this.path.split('/').pop()))) : '');
    const key = JSON.stringify([this.path, this.web ? '' : files.stamp, lang]);
    if (key === this.key) return;
    this.key = key;
    if (!this.path) return this.body.replaceChildren(h('p', { className: 'nil' }, t('还没有文件。agent 做出网页，或你在上面输入地址后，会显示在这里。', 'Nothing here yet. Pages that the agent makes show up here, or enter an address above.')));
    if (this.page && isLocal) {
      this.where().then((src) => {
        if (key !== this.key) return;
        // Pages have an address of their own, so they cannot reach this one.
        const frame = h('iframe', { src, title: this.path, sandbox: 'allow-scripts allow-same-origin allow-forms allow-modals allow-downloads', allow: 'clipboard-write; fullscreen' });
        this.body.replaceChildren(h('div', { className: 'paper' }, frame));
      }, (e) => { if (key === this.key) this.body.replaceChildren(h('p', { className: 'nil' }, e.message)); });
      return;
    }
    fileBody(this.ws, this.path).then((f) => {
      if (key !== this.key) return f.release();
      this.release?.();
      this.release = f.release;
      this.body.replaceChildren(h('div', { className: 'paper' }, f.body));
    }, (e) => { if (key === this.key) this.body.replaceChildren(h('p', { className: 'nil' }, e.message)); });
  }
  async where() {
    if (this.web) return this.path;
    this.site ||= (await api('POST', `/workspaces/${this.ws}/site`)).url;
    const [, path, rest] = this.path.match(/^([^?#]*)(.*)$/);
    return this.site + '/' + path.split('/').map(encodeURIComponent).join('/') + rest;
  }
}
// Pages are served on this computer only.
const isLocal = ['127.0.0.1', 'localhost', '[::1]'].includes(location.hostname);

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
      const usual = usualModel(a.id), all = [{ id: '', name: usual ? t(`默认（${usual}）`, `Default (${usual})`) : t('默认型号', 'Default model') }, ...(a.models || [])];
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
  const known = () => JSON.stringify(state.agents.map((a) => [a.models, a.default]));
  let before = known();
  api('POST', '/models').catch(() => {});
  const watch = setInterval(() => { if (!menu.isConnected) clearInterval(watch); else if (known() !== before) { before = known(); fill(); } }, 500);
  fill();
  input.focus();
}

// popup shows a small menu next to a button; a click elsewhere closes it.
function popup(anchor, cls, ...kids) {
  const el = h('div', { className: 'menu ' + cls, popover: 'auto', ontoggle: (e) => { if (e.newState === 'closed') { el.remove(); anchor.classList.remove('on'); if (anchor.isConnected) anchor.focus({ preventScroll: true }); } } }, kids);
  (anchor.closest('dialog') || document.body).append(el); // everything outside of an open dialog cannot be clicked
  el.showPopover();
  const a = anchor.isConnected ? anchor.getBoundingClientRect() : anchor.was || anchor.getBoundingClientRect(), box = el.getBoundingClientRect();
  el.style.left = Math.max(8, Math.min(/repop|left1/.test(cls) && a.left + box.width < innerWidth - 8 ? a.left : cls.includes('mid1') ? (a.left + a.right - box.width) / 2 : a.right - box.width, innerWidth - box.width - 8)) + 'px';
  if (a.top > innerHeight - a.bottom && !(/^(optm|redo1)/.test(cls) && box.height < innerHeight - a.bottom - 14)) el.style.bottom = innerHeight - a.top + 6 + 'px'; else el.style.top = a.bottom + 6 + 'px';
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
    this.text = h('textarea', { rows, oninput: () => { this.touched = Date.now(); this.grow(); this.changed?.(); },
      // While an input method is composing, Enter picks a word.
      onkeydown: (e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && e.keyCode !== 229) { e.preventDefault(); this.el.requestSubmit(); } } });
    this.ghost = new Ghost(this.text, () => this.words?.() || []);
    this.at = new Mention(this);
    this.addressee = h('span', { className: 'to1' });
    this.left = h('div', { className: 'tools g1' });
    this.right = h('div', { className: 'tools' });
    this.el = h('form', { className: 'box', onclick: (e) => { if (e.target === this.el) this.focus(); }, onsubmit: (e) => { e.preventDefault(); if (this.value) this.submit(); } }, this.at.el, h('div', { className: 'field1' }, this.text, this.ghost.el), h('div', { className: 'toolrow' }, this.addressee, this.left, this.right));
  }
  get value() { return this.text.value.trim(); }
  set value(v) { this.text.value = v; this.grow(); this.ghost.look(); }
  grow() { this.text.style.height = 'auto'; if (this.text.value) this.text.style.height = Math.min(this.text.scrollHeight, 260) + 'px'; }
  focus() { this.text.focus({ preventScroll: true }); }
  tools(left, right) { paint(this.left, left); paint(this.right, right); }
  // address names who the next message is for, or nobody else than usual.
  address(who) {
    this.to = who;
    paint(this.addressee, who ? h('span', { className: 'mchip' }, agentIcon(who.agent), h('span', { className: 'el' }, who.label), button('x', t('不指定', 'Nobody in particular'), () => { this.address(null); this.focus(); })) : '');
  }
  // letter is what is to be sent, and to whom. A name that was typed in full
  // counts as well.
  get letter() {
    if (this.to) return { to: this.to, text: this.value };
    const m = this.value.match(/^[@＠](\S+?)[\s，,：:]+([\s\S]+)$/), who = m && (this.people?.(m[1]) || []).find((p) => p.label.toLowerCase().replace(/\s/g, '') === m[1].toLowerCase());
    return who ? { to: who, text: m[2].trim() } : { to: null, text: this.value };
  }
}

// Mention offers names when the user types an @.
class Mention {
  constructor(box) {
    this.box = box;
    this.el = h('div', { className: 'at1', role: 'listbox', popover: 'manual' }); // above everything, or folds would cut it off
    const { text } = box;
    text.addEventListener('input', () => this.look());
    text.addEventListener('blur', () => setTimeout(() => { if (document.activeElement !== text) this.close(); }, 150));
    text.addEventListener('keydown', (e) => {
      if (!this.open || e.isComposing || e.keyCode === 229) return;
      const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
      if (step) { this.now = (this.now + step + this.list.length) % this.list.length; this.draw(); } else if (e.key === 'Enter' && this.list[this.now].name && !this.list[this.now].value && !this.list[this.now].more && !this.list[this.now].args && this.word.slice(1).toLowerCase() === this.list[this.now].name) return this.close(); else if (e.key === 'Enter' && !e.shiftKey || e.key === 'Tab') this.pick(this.list[this.now], e.key === 'Tab'); else if (e.key === 'Escape') this.close(); else return;
      e.preventDefault();
      e.stopImmediatePropagation();
    }, true);
  }
  look() {
    const orders = this.box.orders?.() || [], o = orders.length && this.box.text.value.match(/^[/／]([\w-]*)(?:\s+(\S*))?$/);
    if (o) {
      // Behind a command with a few choices come these.
      const of = o[2] != null && orders.find((p) => p.args && p.name === o[1].toLowerCase());
      this.list = o[2] == null ? orders.filter((p) => p.name.startsWith(o[1].toLowerCase())) : of ? of.args.filter(([v]) => v.startsWith(o[2].toLowerCase())).map(([v, hint]) => ({ name: of.name, value: v, agent: of.agent, label: v, hint })) : [];
      this.word = o[0];
      if (!this.list.length) return this.close();
      this.now = 0;
      return this.draw();
    }
    const { text } = this.box, m = this.box.people && text.value.slice(0, text.selectionStart).match(/(^|[^\w.])([@＠]([^\s@＠]{0,24}))$/); // not in an address, but Chinese has no space before it
    const word = (m?.[3] || '').toLowerCase(), all = m ? this.box.people(word) : [];
    // The beginning of a name counts more than that of a later word in it, and
    // both more than the middle of a word: @cod is Codex, not Claude Code.
    const rank = (p) => { const l = `${p.label} ${p.agent}`.toLowerCase(); return !word || l.startsWith(word) || p.agent.startsWith(word) ? 0 : l.split(/[\s·-]+/).some((w) => w.startsWith(word)) ? 1 : l.includes(word) ? 2 : 3; };
    this.list = all.filter((p) => rank(p) < 3).sort((a, b) => rank(a) - rank(b)).slice(0, 8);
    this.word = m && m[2];
    if (!this.list.length) return this.close();
    this.now = 0;
    this.draw();
  }
  draw() {
    if (!this.open) this.el.showPopover();
    this.open = true;
    const first = this.list[0], own = first.value ? -1 : this.list.findIndex((p) => p.own); // where the commands of its CLI begin
    paint(this.el, this.list.flatMap((p, i) => [i === own ? h('p', { className: 'dim atn atown' }, agentIcon(p.agent), agentName(p.agent)) : '', h('button', { type: 'button', role: 'option', 'aria-selected': String(i === this.now), onpointerdown: (e) => { e.preventDefault(); this.pick(p); } }, p.name ? '' : agentIcon(p.agent), h('b', { className: 'el' + (p.name ? ' cmd1' : '') }, p.label), h('span', { className: 'dim el g1' }, p.hint || ''), p.member || p.name ? '' : roomMark(p.agent))]).filter(Boolean));
    this.el.querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' });
    const box = this.box.el.getBoundingClientRect(), [top, bottom] = caretLine(this.box.text), up = top > Math.min(330, innerHeight - bottom);
    Object.assign(this.el.style, { left: box.left + 6 + 'px', maxWidth: box.width - 12 + 'px', top: up ? 'auto' : bottom + 6 + 'px', bottom: up ? innerHeight - top + 6 + 'px' : 'auto' });
  }
  close() { if (this.open && this.el.isConnected) this.el.hidePopover(); this.open = false; }
  pick(p, only) {
    if (p.value) {
      this.box.value = `/${p.name} ${p.value}`;
      this.close();
      this.box.focus();
      return only || this.box.el.requestSubmit();
    }
    if (p.name) {
      this.box.text.value = '/' + p.name + (p.more || p.args ? ' ' : '');
      this.close();
      this.box.grow();
      this.box.text.dispatchEvent(new Event('input'));
      if (!p.args) this.close(); // it is written in full now
      return this.box.focus();
    }
    const { text } = this.box, end = text.selectionStart, from = end - this.word.length;
    // At the beginning it says who the message is for. Further on, or where
    // several can be named, it stays in the text.
    const inline = this.box.inline || this.box.to || text.value.slice(0, from).trim(), name = inline ? `@${handle(p)} ` : '';
    text.value = text.value.slice(0, from) + name + (name || !from ? text.value.slice(end).replace(/^ +/, '') : text.value.slice(end));
    text.setSelectionRange(from + name.length, from + name.length);
    this.close();
    this.box.grow();
    if (!inline) this.box.address(p);
    text.dispatchEvent(new Event('input'));
    this.box.focus();
  }
}

// caretLine is where the line with the caret is on the screen, top and bottom. A
// copy of the text field finds that out.
function caretLine(text) {
  const css = getComputedStyle(text), at = h('span', {}, '\u200b'), copy = h('div', { style: 'position:fixed;visibility:hidden;white-space:pre-wrap;overflow-wrap:break-word;top:0;left:0' }, text.value.slice(0, text.selectionStart), at);
  for (const k of ['font', 'letterSpacing', 'lineHeight', 'padding', 'boxSizing']) copy.style[k] = css[k];
  copy.style.width = text.clientWidth + 'px';
  document.body.append(copy);
  const r = text.getBoundingClientRect(), y = at.offsetTop, tall = at.offsetHeight;
  copy.remove();
  const top = Math.min(Math.max(r.top + y - text.scrollTop, r.top), r.bottom - tall);
  return [top, top + tall];
}
// handle is a name as it stands behind an @.
const handle = (p) => p.label.replace(/\s+/g, '-');
const literal = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'); // for a regular expression
// mentioned finds who is named with an @ in a text, each once.
function mentioned(text, people) {
  const out = [];
  for (const { index } of text.matchAll(/[@＠]/g)) {
    if (/[\w.]/.test(text[index - 1] || '')) continue; // an address
    const rest = text.slice(index + 1).toLowerCase();
    const best = people.flatMap((p) => [handle(p), p.label, p.member ? '' : p.agent].map((n) => [n.toLowerCase(), p])).filter(([n]) => n && rest.startsWith(n) && !(/\w$/.test(n) && /^[\w-]/.test(rest.slice(n.length)))).sort((a, b) => b[0].length - a[0].length)[0];
    if (best && !out.some((x) => x.agent === best[1].agent && x.model === best[1].model && x.member === best[1].member)) out.push({ ...best[1], as: text.slice(index + 1, index + 1 + best[0].length) });
  }
  return out;
}
// roomOf is how much of its plan an agent has used, as far as it is known.
function roomOf(agent) {
  const w = state.accounts?.find((x) => x.agent === agent)?.accounts.find((a) => a.active)?.usage?.windows || [];
  if (!w.length) return null;
  const top = w.reduce((a, b) => (usedNow(b) > usedNow(a) ? b : a));
  return { used: Math.round(usedNow(top)), resets: top.resets };
}
const roomText = (agent) => { const u = roomOf(agent); return u ? t(`已用 ${u.used}%`, `${u.used}% used`) : ''; };
const roomMark = (agent) => { const u = roomOf(agent); return u ? h('span', { className: 'num ' + (u.used >= 90 ? 'red' : u.used >= 75 ? 'amb' : 'dim'), title: u.resets ? t('恢复：', 'Resets: ') + inTime(u.resets) : '' }, u.used >= 99.5 ? t('额度已用完', 'used up') : roomText(agent)) : ''; };

// byModel lists the agents, and their models once something was typed.
const byModel = (agents, word, hint) => agents.flatMap((a) => [{ agent: a.id, model: '', label: a.name, hint }, ...(word ? (a.models || []).map((m) => ({ agent: a.id, model: m.id, label: m.name || m.id, hint: a.name })) : [])]);

// ---------- conversations ----------

const talks = new Map(); // by member key

// brief is a short number for a long text, to notice that it has changed.
const brief = (s = '') => { let n = 0; for (let i = 0; i < s.length; i++) n = n * 31 + s.charCodeAt(i) | 0; return n; };
const plain = (s) => String(s || '').split(/\s+/).filter(Boolean).join(' ');
// gist is the first line of Markdown that reads as a sentence, like headline in Go.
const gist = (md) => String(md || '').replace(/!?\[([^\]\n]*)\]\([^)\n]*\)/g, '$1').split('\n').map((l) => l.replace(/\*\*|`/g, '').trim().replace(/^[#>\-* ]+/, '')).find((l) => l && !l.startsWith('|'))?.slice(0, 160) || '';
// The record of a team keeps only the beginning of long texts.
const sameText = (full, kept) => { const a = plain(full), b = plain(kept); return a === b || b.endsWith('…') && a.startsWith(b.slice(0, -1)); };
// Tengen wakes a lead that rests while there is news. Nobody said that.
const isWake = (ask) => /^\[Tengen\] /.test(ask || '');
const gap = (name) => (/^\w/.test(name) ? ' ' : '') + name + (/\w$/.test(name) ? ' ' : ''); // between Chinese and Latin letters
const roleName = (y) => (y.parent ? y.name || agentName(y.agent) : y.team?.length || helpersOf(y).length ? t('负责人', 'Lead') : agentName(y.agent));
const chip = (y) => h('button', { type: 'button', className: 'mchip', 'data-id': y.id, onclick: () => openHelper(y.id) }, agentIcon(y.agent), h('span', { className: 'el' }, roleName(y)));
const offset = (at, from) => { const s = Math.floor((ms(at) - ms(from)) / 1000); return at && from && s >= 0 ? `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}` : ''; };

// ---------- tokens ----------

// Agents send the whole conversation again with each request. What the service
// still has of it is counted apart, or it would hide everything else.
const tokensOf = (turns) => (turns || []).reduce((a, { tokens: n }) => (n ? { in: (a?.in || 0) + n.in, cached: (a?.cached || 0) + n.cached, out: (a?.out || 0) + n.out } : a), null);
const short = (n) => (n < 1000 ? String(n) : n < 9950 ? (n / 1000).toFixed(1) + 'k' : n < 999500 ? Math.round(n / 1000) + 'k' : (n / 1e6).toFixed(n < 9.95e6 ? 1 : 0) + 'M');
const spent = (n) => (n ? short(n.in + n.out) + ' token' : '');
const tokenHint = (n) => (n ? t(`新输入 ${n.in.toLocaleString()}，输出 ${n.out.toLocaleString()}；另有缓存输入 ${n.cached.toLocaleString()}`, `${n.in.toLocaleString()} new input, ${n.out.toLocaleString()} output; ${n.cached.toLocaleString()} cached input besides`) : '');

// atMoment says in a few words when that was: right after a helper has handed
// over, or after its files were taken over.
const atMoment = (m) => { const y = state.terminals.find((z) => z.id === m.helper), who = y ? roleName(y) : t('帮手', 'Helper'); return m.kind === 'merge' ? t(`取回 ${who} 的文件之后`, `After the files of ${who} were taken over`) : t(`${who} 交回之后`, `After ${who} handed over`); };

// cardAt shows a small card next to what was pressed, which stays lit.
function cardAt(anchor, label, cls, ...kids) {
  const el = popup(anchor, ['redo1', anchor.matches('.rback') ? 'left1' : anchor.matches('.askd > .bk') ? '' : 'mid1', cls].join(' '), kids);
  el.setAttribute('role', 'dialog');
  el.setAttribute('aria-label', label);
  anchor.classList.add('on');
  return el;
}
// asked gets what a card has to say. The button may be drawn anew until then.
function asked(anchor, path) { anchor.was = anchor.getBoundingClientRect(); return act(null, () => api('GET', path)); }
// Chinese breaks anywhere, so what stands between two marks is kept together.
const lines = (list) => list.filter(Boolean).map((x) => h('p', {}, x.split(/(?<=[，。])/).map((y) => h('span', {}, y))));

// momentsCard lists where a team can go back to.
async function momentsCard(talk, anchor) {
  const list = await asked(anchor, `/workspaces/${talk.ws}/moments`);
  if (!list) return;
  if (!list.length) return toast(t('还没有可以退回的位置。有帮手交回结果后就有了。', 'There is nowhere to go back to yet. The first is when a helper hands over.'));
  const row = (m) => { const y = state.terminals.find((z) => z.id === m.helper); return h('li', {}, h('button', { type: 'button', className: `mo1 ${m.kind === 'you' ? 'said' : m.kind} ${y?.agent || ''}`, onclick: () => { el.hidePopover(); backCard(talk, m.kind === 'you' ? { terminal: m.terminal, id: m.turn } : m, anchor); } },
    h('i', {}), h('span', { className: 'mot' }, h('b', { className: 'el' }, m.kind === 'you' ? t('你说这句话之前', 'Before you said this') : atMoment(m)), h('small', { className: 'dim el' }, plain(m.text || ''))), h('span', { className: 'num dim' }, when(m.at)))); };
  const el = cardAt(anchor, t('退回到哪里？', 'Go back to where?'), '', h('ol', { className: 'mos' }, list.map(row)));
  el.querySelector('.mo1').focus();
}

// backCard goes back to before something the user has said or, with a mark, to
// a moment in the work of a team. Without either it brings back what was put away.
async function backCard(talk, y, anchor) {
  const { ws } = talk, at = y?.mark ? { mark: y.mark } : y ? { terminal: y.terminal, turn: y.id } : {};
  const v = await asked(anchor, `/workspaces/${ws}/back?${new URLSearchParams(at)}`);
  if (!v) return;
  const files = h('input', { type: 'checkbox', checked: !v.noFiles, disabled: !!v.noFiles || !y, onchange: () => draw() }), say = h('div', {}), send = h('button', { className: 'btn p' }), count = h('span', {});
  const undo = () => v.applied && files.checked;
  const why = /folder itself/.test(v.noFiles) ? t('它直接在你的文件夹里工作，所以文件不会动。', 'It works in your folder itself, so the files stay as they are.') : /did not go back/.test(v.noFiles) ? t('上次只退了对话，所以文件不会动。', 'Only the conversation went back, so the files stay as they are.') : t('这句话没有存文件，只能退对话。', 'The files were not kept before this message. Only the conversation can go back.');
  const names = (l) => l.join(t('、', ', ')), fate = (label, l, more = '') => (l?.length ? [h('dt', {}, label), h('dd', {}, names(l), more ? h('span', { className: 'dim' }, more) : '')] : '');
  const crew = v.team && [v.keep, v.again, v.return, v.away].some((l) => l?.length) ? h('dl', { className: 'fate' }, fate(t('保留成果', 'Keep their results'), v.keep), fate(t('重做手上的活', 'Begin again'), v.again, v.spend ? t(`（上次用了约 ${short(v.spend)} token）`, ` (took about ${short(v.spend)} tokens)`) : ''), fate(t('回来', 'Come back'), v.return), fate(t('收起', 'Put away'), v.away)) : '';
  const choice = y && !v.team && !v.noFiles, act1 = y ? t('退回', 'Go back') : t('恢复', 'Bring back');
  const draw = () => {
    const n = files.checked && v.files ? t(`${v.files} 个文件会变`, `${v.files} ${v.files > 1 ? 'files change' : 'file changes'}`) : '', more = n && !choice ? t(`，${n}`, `, and ${n}`) : '';
    count.textContent = t('文件也退回', 'The files go back too') + (n ? t(`（${n}）`, ` (${n})`) : '');
    say.replaceChildren(...lines([
      y?.mark ? t(`负责人从那一轮的开头重来${more}。可以恢复。`, `The lead begins that round again${more}. You can undo this.`)
        : y ? t(`${v.turns > 1 ? `从这句话起的 ${v.turns} 轮` : '这一轮'}会收起，原话放回输入框${more}。可以恢复。`, `${v.turns > 1 ? `The ${v.turns} rounds from here on are` : 'This round is'} put away, and the message goes back into the box${more}. You can undo this.`)
          : t(`回到退回之前${more}。${v.turns ? `新说的 ${v.turns} 轮会收起。` : ''}`, `As it was before you went back${more}. ${v.turns ? `What was said since then (${v.turns}) is put away.` : ''}`),
      undo() && t('已经采用的改动，会先从项目里撤销。', 'What was applied is taken out of the project first.'),
      v.rests && t('当时没做完的，恢复后说一句“继续”才接着做。', 'Say “go on” afterwards for what was not finished then.'),
      v.noFiles && why]));
    send.textContent = undo() ? t(`撤销采用并${act1}`, `Undo and ${act1.toLowerCase()}`) : v.working ? t(`停下并${act1}`, `Stop and ${act1.toLowerCase()}`) : act1;
  };
  let text = false; // the conversation goes on in words
  const form = h('form', { onsubmit: async (e) => {
    e.preventDefault();
    if (send.disabled) return;
    const was = send.textContent;
    send.disabled = true; send.textContent = t('正在退回…', 'Going back…');
    try { await api('POST', `/workspaces/${ws}/back`, { ...at, files: files.checked, stop: v.working, undo: undo(), ...(text ? { text } : {}) }); } catch (e) {
      send.disabled = false; send.textContent = was;
      // The CLI of another version, or its record, may not allow it.
      const [name, no] = e.message.split(' could not go back in its conversation');
      if (no == null || text || !el.isConnected) return toast(explain(e.message), true);
      text = true;
      form.replaceChildren(h('h3', {}, t(`${name} 没能退回对话`, `${name} could not go back`)), h('footer', {}, h('div', {}, lines([t('什么都没有改。可以开一个新会话，把之前的对话用文字告诉它，读过的文件它需要时会再读。', 'Nothing has changed. A new conversation can be told in words what was said before. It reads files again when it has to.')])), send));
      send.textContent = t('用文字接上', 'Go on in words'); send.focus();
      return;
    }
    if (el.isConnected) el.hidePopover();
    if (y && !y.mark) { const { box } = talk; box.value = v.ask + (box.value ? '\n\n' + box.value : ''); box.focus(); }
    talk.sent = null;
    talk.follow.back();
    talk.load();
  } }, y?.mark ? h('h3', {}, atMoment(y)) : '', crew, choice ? h('label', { className: 'check1' }, files, count) : '', h('footer', {}, say, send));
  draw();
  const el = cardAt(anchor, y?.mark ? t('退回到这一步', 'Go back to this moment') : y ? t('回到这句话之前', 'Go back to before this message') : t('恢复退回前的样子', 'Bring back what was put away'), y || crew || v.rests || v.noFiles ? '' : 'fit1', form);
  send.focus();
}

// redoCard has a helper do something again, or without y brings back what it had
// done before. It stands next to what was pressed, and only says what is not
// as one would expect.
async function redoCard(talk, y, anchor) {
  const id = talk.child, at = y ? { turn: y.id } : { back: true };
  const v = await asked(anchor, `/terminals/${id}/redo?${new URLSearchParams(at)}`);
  if (!v) return;
  const names = (l) => l.join(t('、', ', ')), over = v.over?.length ? names(v.over.slice(0, 3)) + (v.over.length > 3 ? t(` 等 ${v.over.length} 个文件`, ` and others, ${v.over.length} in all`) : '') : '';
  const first = y ? (v.turns > 1 ? t(`从这里开始的 ${v.turns} 轮会收起，可以恢复。`, `The ${v.turns} rounds from here on are put away. You can undo this.`) : t('现在的成果会收起，可以恢复。', 'The present result is put away. You can undo this.')) : t('换回之前的成果，还能再换回来。', 'The result from before is back. You can switch again.');
  const more = [
    v.lead && (v.working ? t('它和负责人都会先停下。', 'It and the lead are stopped first.') : t('负责人会先停下，再接着做。', 'The lead is stopped first, and goes on after.')),
    over && t(`${over} 后来又改过，会在现有内容上改。`, `${over} changed since then, so it works on top of what is there now.`),
    v.others?.length && t(`${names(v.others)} 用过它的旧成果，负责人会再核对。`, `${names(v.others)} began with its earlier result. The lead checks that again.`),
    v.crew?.length && t(`它自己的帮手（${names(v.crew)}）也会收起。`, `Its own helpers (${names(v.crew)}) are put away too.`),
    v.applied && t('项目里已采用的不变，之后要再采用一次。', 'The project keeps what was applied until you apply again.')].filter(Boolean);
  const verb = y ? t('重做', 'Do it again') : t('恢复', 'Bring back'), send = h('button', { className: 'btn p' }, v.working || v.lead ? t(`停下并${verb}`, y ? 'Stop and redo' : 'Stop and bring back') : verb);
  const box = y && h('textarea', { rows: 2, placeholder: t('这次要注意什么？可以不写', 'What to mind this time? Optional'), 'aria-label': t('这次要注意什么', 'What to mind this time'), onkeydown: (e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && e.keyCode !== 229) { e.preventDefault(); form.requestSubmit(); } } });
  const form = h('form', { onsubmit: async (e) => {
    e.preventDefault();
    if (send.disabled) return;
    const was = send.textContent;
    send.disabled = true; send.textContent = t('正在准备…', 'Preparing…');
    try { await api('POST', `/terminals/${id}/redo`, { ...at, note: box ? box.value : '', stop: v.lead }); } catch (e) { send.disabled = false; send.textContent = was; return toast(explain(e.message), true); }
    if (el.isConnected) el.hidePopover();
    talk.sent = null;
    talk.follow.back();
    talk.load();
  } }, box || '', h('footer', {}, h('div', {}, lines([first, ...more])), send));
  const el = cardAt(anchor, y ? t('重做这件活', 'Do this again') : t('恢复重做之前的成果', 'Bring back the earlier result'), y || more.length ? '' : 'fit1', form);
  (box || send).focus();
}

// tokenView shows what a conversation has used, by agent and by request.
async function tokenView(ws) {
  const lead = leadOf(ws), crew = lead ? crewOf(lead).map(({ y }) => y) : [];
  const got = await act(null, () => Promise.all([api('GET', `/workspaces/${ws}/chat`), ...crew.map((y) => api('GET', `/terminals/${y.id}/result`).catch(() => []))]));
  if (!got) return;
  const [chat, ...helped] = got, who = [];
  const gone = [...new Set([...termsOf(ws), ...crew])].map((y) => y.spent).filter(Boolean).reduce((a, n) => tokensOf([{ tokens: a }, { tokens: n }]), null);
  for (const id of new Set(chat.map((y) => y.terminal))) { const y = state.terminals.find((z) => z.id === id); if (y) who.push({ y, turns: chat.filter((z) => z.terminal === id) }); }
  crew.forEach((y, i) => who.push({ y, turns: helped[i] }));
  const cells = (n) => (n ? [n.in, n.out, n.cached].map((k) => h('td', { title: k.toLocaleString() }, short(k))) : h('td', { colSpan: 3, className: 'dim' }, t('没有数字', 'Not known')));
  const all = tokensOf([...who.flatMap((z) => z.turns), { tokens: gone }]), starts1 = chat.filter((y) => !isWake(y.ask));
  const asked = starts1.map((y, i) => ({ ask: y.ask, sum: tokensOf([...chat, ...helped.flat()].filter((z) => turnAt(starts1, z.start) === i)) }));
  const table = (first, rows, sum) => h('table', { className: 'tk' }, h('thead', {}, h('tr', {}, h('th', {}, first), h('th', {}, t('新输入', 'New input')), h('th', {}, t('输出', 'Output')), h('th', { className: 'dim' }, t('缓存输入', 'Cached')))), h('tbody', {}, rows), sum ? h('tfoot', {}, h('tr', {}, h('th', {}, t('合计', 'Total')), cells(sum))) : '');
  dialog(t('token 用量', 'Tokens used'), [h('div', { className: 'tks' },
    all ? h('p', { className: 'tkn' }, h('b', {}, short(all.in + all.out)), ' token', h('span', { className: 'dim' }, t('（新输入 + 输出）', ' (new input and output)'))) : '',
    table('AI', who.map(({ y, turns }) => h('tr', {}, h('th', {}, h('span', { className: 'tkw' }, agentIcon(y.agent), h('span', { className: 'el' }, roleName(y)), h('span', { className: 'dim el' }, modelLabel(y.agent, turns.findLast((z) => z.model)?.model || y.model) || agentName(y.agent)))), cells(tokensOf(turns)))).concat(gone ? h('tr', {}, h('th', {}, t('已收起的部分', 'What was put away')), cells(gone)) : []), all),
    asked.length > 1 ? table(t('每次要求', 'By request'), asked.map(({ ask, sum }) => h('tr', {}, h('th', {}, h('span', { className: 'el tkw' }, plain(ask))), cells(sum)))) : '',
    h('p', { className: 'dim' }, t('每次请求都会把之前的对话重新发一遍，服务器还存着的那部分是“缓存输入”，通常便宜得多，所以单独列出。', 'Each request sends the conversation so far again. What the service still has of it is cached input, which usually costs much less, so it stands apart.')),
    h('p', { className: 'dim' }, t('数字来自各家命令行工具自己的记录。Codex 和 Antigravity 自己建的子代理、起标题这类后台小请求没有算进去。', 'The numbers are those of the command line tools. Subagents that Codex and Antigravity start by themselves and small requests in the background, such as for titles, are not included.')))], '', null, 'wide');
}

// atWork tells in a few words what an agent does now.
function atWork(x) {
  const s = look(x), step = talks.get(x.parent ? x.id : x.workspaceId)?.turns?.at(-1)?.steps?.at(-1);
  if (s === 'blocked') { const about = x.menu && readMenu(x.menu, x.status.msg)?.about; return { s, text: stateText(x) + (about ? (lang === 'zh' ? '：' : ': ') + about : ''), about }; }
  if (x.compacting) return { s: 'working', text: t('正在压缩上下文', 'Summarizes its context') };
  if (slow(x)) return { s, text: slow(x), slow: true };
  if (x.judge === 'lead') return { s: 'asking', text: [stateText(x), x.menu && readMenu(x.menu, x.status.msg)?.about].filter(Boolean).join(lang === 'zh' ? '：' : ': ') };
  if (x.question) return { s: 'asking', text: t('等负责人回答', 'Waits for the lead'), about: x.question };
  if (s !== 'working') return { s, text: s === 'error' ? (x.limit ? t('额度用完了', 'Its plan is used up') : x.failed || x.status.msg) || stateText(x) : s === 'done' ? x.answer || stateText(x) : stateText(x) };
  const out = helpersOf(x).filter((y) => ['working', 'blocked'].includes(look(y))).length;
  if (out && step?.kind === 'team' && /\bwait\b/.test(step.text)) return { s: 'waiting', text: t(`等 ${out} 个帮手`, `Waits for ${out} helper(s)`) };
  if (step?.kind === 'say') return { s, text: step.text };
  if (step && STEPS()[step.kind]) return { s, text: STEPS()[step.kind] + ' ' + step.text, code: true };
  return { s, text: x.status.msg || t('正在工作', 'Working') };
}

// story puts in order what happened during one request. A remark and the steps
// after it are one part; what goes on between the agents stands between them.
function story(steps, events) {
  const all = [...steps, ...events].map((p, n) => ({ ...p, n })).sort((a, b) => (a.at && b.at ? ms(a.at) - ms(b.at) : 0) || a.n - b.n);
  const rows = [];
  let parts = 0;
  for (const { n, ...p } of all) {
    const last = rows.at(-1);
    if (p.kind === 'say') rows.push({ id: 's' + parts++, say: p.text, at: p.at, steps: [] });
    else if (p.kind === 'you' && !p.event) rows.push({ id: 'y' + parts++, kind: 'heard', text: p.text, at: p.at });
    else if (!p.event) { if (last?.steps) last.steps.push(p); else rows.push({ id: 's' + parts++, say: '', at: p.at, steps: [p] }); }
    else if (p.kind === 'start' && last?.kind === 'start' && !p.with && !last.with) { last.who.push(p.helper); last.text = ''; }
    else {
      const asked = !p.mine && ['reply', 'you-reply'].includes(p.kind) && rows.findLast((r) => r.kind === 'ask' && r.who[0] === p.helper && !r.reply);
      if (asked) Object.assign(asked, { reply: p.text, byUser: p.kind === 'you-reply' });
      else rows.push({ id: 'e' + p.at + p.kind + p.helper, node: p.mark, with: p.with, kind: p.kind, who: [p.helper], text: p.text, at: p.at, mine: p.mine });
    }
  }
  return rows;
}
const counted = (steps) => { const n = {}; for (const p of steps) n[p.kind] = (n[p.kind] || 0) + 1; return Object.entries(n).map(([k, c]) => COUNTS(c)[k]).filter(Boolean).join(t('，', ', ')); };

// Part shows a remark with its steps. While it is going on, the latest steps
// stand below it; later it is one line that can be opened.
class Part {
  constructor(round, id) {
    this.round = round;
    this.id = id;
    this.gut = h('span', { className: 'gut' });
    this.title = h('span', { className: 'sgt' });
    this.meta = h('span', { className: 'meta' });
    this.more = h('span', { className: 'more2' });
    this.list = h('div', { className: 'stl' });
    this.head = h('button', { type: 'button', className: 'sgh', onclick: () => { const { open, follow } = round.talk; open.set(this.id, !open.get(this.id)); if (!round.live) follow.off(); this.unfold(); } }, this.title, this.meta, icon('chev', 'turnc'));
    this.steps = fold(false, h('div', { className: 'stw' }, this.more, this.list));
    this.el = h('div', { className: 'sg' }, this.gut, h('div', { className: 'sgb' }, this.head, this.steps));
    this.row = h('div', { className: 'row' }, h('div', {}, this.el));
    this.row.unit = this;
  }
  unfold() {
    const on = !!this.round.talk.open.get(this.id);
    this.el.classList.toggle('open', on);
    this.head.setAttribute('aria-expanded', String(on));
    setFold(this.steps, this.count && (on || this.age === 'live'));
  }
  draw(p, age, from, agent) {
    const n = p.steps.length, last = p.steps.at(-1);
    Object.assign(this, { age, count: n });
    this.el.className = `sg ${age}${p.say ? '' : ' mute1'}${n > 3 ? ' many' : ''}`;
    paint(this.gut, age === 'live' ? mark('working', '', agent) : offset(p.at, from));
    paint(this.title, p.say || [h('span', { className: 'sum' }, counted(p.steps)), h('code', { className: 'el' }, last?.text)]);
    this.title.classList.toggle('cnts', !p.say);
    this.head.title = p.say ? '' : counted(p.steps);
    this.head.disabled = !n && age !== 'past';
    this.meta.textContent = n && age !== 'live' ? t(`${n} 步`, `${n} step${n > 1 ? 's' : ''}`) : '';
    this.more.textContent = n > 3 ? t(`前 ${n - 3} 步`, `${n - 3} earlier`) : '';
    keep(this.list, p.steps.map((q, i) => [i, q.kind + q.text + (i === n - 1 && age === 'live'), () => h('div', { className: 'st1' + (i === n - 1 && age === 'live' ? ' cur' : '') }, h('span', { className: 'dim' }, STEPS()[q.kind]), h('code', { title: q.text }, q.text), i === n - 1 && age === 'live' && q.at ? h('time', { className: 'lag', 'data-lag': q.at }) : '')]));
    this.unfold();
    return this.row;
  }
}
setInterval(() => { for (const el of document.querySelectorAll('[data-lag]')) { const d = Date.now() - ms(el.dataset.lag); el.textContent = d >= 5000 ? span(d) : ''; } }, 1000);

// Round shows one request: what was asked, what was done for it, the answer.
class Round {
  constructor(talk) {
    this.talk = talk;
    this.ask = h('div', { className: 'askd' });
    this.label = h('span');
    this.head = h('button', { type: 'button', className: 'thead', onclick: () => { const on = this.body.classList.contains('folded'); talk.open.set(this.id, on); if (on) talk.follow.off(); this.unfold(); } }, this.label, icon('chev', 'turnc'));
    this.sums = h('p', { className: 'kinds dim' });
    this.earlyText = h('span');
    this.early = fold(false, h('button', { type: 'button', className: 'early1', onclick: () => { talk.open.set(this.id + '/early', !talk.open.get(this.id + '/early')); this.unfold(); } }, h('span', { className: 'gut' }, icon('chev', 'turnc')), this.earlyText));
    this.rows = h('div', { className: 'rows' });
    this.body = h('div', { className: 'told' }, this.sums, this.early, this.rows);
    this.sig = h('span', { className: 'gut' });
    this.what = swapper();
    this.extra = h('span', { className: 'extra dim' });
    this.now = h('div', { className: 'now', role: 'status' }, this.sig, this.what, this.extra);
    this.tail = fold(false, this.now);
    this.out = h('div', { className: 'out' });
    this.el = h('section', { className: 'tn' }, this.ask, this.head, this.body, this.tail, this.out);
    this.el.round = this;
  }
  unfold() {
    const { open } = this.talk, on = this.live || !!open.get(this.id), all = !!open.get(this.id + '/early');
    this.body.classList.toggle('folded', !on);
    this.body.classList.toggle('showall', all);
    this.head.setAttribute('aria-expanded', String(on));
    this.head.disabled = this.live;
  }
  // o: whether it is going on, the state of the agent, who asked, and what
  // happened between the agents meanwhile.
  draw(y, i, o) {
    const { talk } = this, { x } = talk;
    this.id = y.terminal + i;
    if (this.live && !o.live && !talk.follow.on && !talk.open.has(this.id)) talk.open.set(this.id, true); // it is being read
    const first = this.live === undefined;
    this.live = o.live;
    paint(this.ask, !y.ask ? '' : isWake(y.ask) ? h('p', { className: 'dim' }, wsOf(talk.ws)?.rewound?.team && Math.abs(ms(y.start) - ms(wsOf(talk.ws).rewound.at)) < 60e3 ? t('负责人从退回的地方接着做', 'The lead goes on from where it went back to') : /does not allow/.test(y.ask) ? t('没有得到允许，它换个办法继续', 'It was not allowed that, and goes on another way') : t('负责人看到了你和帮手说的话', 'The lead read what you said to a helper')) : bubble(y.ask, o.byLead), y.back && !talk.child && !isWake(y.ask) ? h('button', { type: 'button', className: 'bk', title: t('回到这里：对话和文件一起回到说这句话之前', 'Go back here: the conversation and the files, to before this message'), 'aria-label': t('回到这里', 'Go back here'), onclick: (e) => backCard(talk, y, e.currentTarget) }, icon('undo')) : y.back && talk.child && !isWake(y.ask) ? h('button', { type: 'button', className: 'bk', title: t('重做这件活', 'Do this again'), 'aria-label': t('重做', 'Do again'), onclick: (e) => redoCard(talk, y, e.currentTarget) }, icon('redo')) : '', o.plan ? h('details', {}, h('summary', {}, icon('chev'), t('你同意的分工', 'The plan you approved')), h('div', { className: 'plan' }, markdown(o.plan, h))) : '',
      o.brief ? h('details', {}, h('summary', {}, icon('chev'), t('团队简报', 'Team brief')), h('div', { className: 'plan' }, markdown(o.brief[0], h), o.brief[1] ? [h('h4', {}, t('怎样算完成', 'Done when')), markdown(o.brief[1], h)] : '')) : '',
      o.recalled ? h('button', { type: 'button', className: 'recalled dim', title: t('查看项目记录', 'See the project record'), onclick: () => recordView(repoOf(wsOf(talk.ws))) }, icon('list'), t(`带上了项目记录（最近 ${o.recalled} 条）`, `Was told the project record (latest ${o.recalled})`)) : '');
    const steps = (y.steps || []).filter((p) => p.kind !== 'team'), did = steps.filter((p) => p.kind !== 'say' && p.kind !== 'you');
    const rows = story(steps, o.events);
    if (o.pending) rows.push({ id: 'pending', kind: 'you', mine: true, text: o.pending, at: '' });
    const now = o.live ? atWork(x) : null;
    const going = o.live && now.s === 'working' && rows.at(-1)?.steps ? rows.length - 1 : -1;
    const settled = rows.findLastIndex((r, n) => r.steps && n !== going);
    const added = keep(this.rows, rows.map((r, n) => {
      const age = n === going ? 'live' : o.live && n === settled ? 'recent' : 'past';
      return [r.id, JSON.stringify([r, age, r.steps ? 0 : (r.who || []).map((id) => state.terminals.find((z) => z.id === id)?.name), o.live && look(x), lang]), (node) => (r.steps ? (node?.unit || new Part(this, this.id + '/' + r.id)).draw(r, age, y.start, x.agent) : h('div', { className: 'row' + (['done', 'failed', 'redo', 'redo-undone'].includes(r.kind) && !r.mine || /^compact/.test(r.kind) && (r.mine || !r.who?.[0]) ? ' keep' : '') }, h('div', {}, eventRow(r, y, x, o.live), r.node && !r.mine && !talk.child && !x.parent ? h('button', { type: 'button', className: 'bk bk2', title: t('整个团队退回到这一步', 'The whole team goes back to this moment'), 'aria-label': t('退回到这里', 'Go back here'), onclick: (e) => backCard(talk, { mark: r.node, kind: r.kind, helper: r.who[0] }, e.currentTarget) }, icon('undo')) : '')))];
    }));
    if (!first) talk.follow.news(added);
    const hide = o.live ? Math.max(0, rows.length - 8) : 0, early = hide > 1 ? hide : 0;
    [...this.rows.children].forEach((el, n) => el.classList.toggle('gone1', n < early));
    this.earlyText.textContent = t(`前面 ${early} 段 · ${rows.slice(0, early).reduce((a, r) => a + (r.steps?.length || 0), 0)} 步`, `${early} earlier · ${rows.slice(0, early).reduce((a, r) => a + (r.steps?.length || 0), 0)} steps`);
    setFold(this.early, early);
    this.sums.textContent = o.live ? '' : counted(did);
    const helpers = new Set(o.events.filter((e) => e.kind === 'start').map((e) => e.helper)).size;
    this.head.hidden = !o.live && !rows.length && !o.tokens;
    this.head.title = tokenHint(o.tokens);
    paint(this.label, o.fresh ? t('已发送', 'Sent') : o.live ? [t('已用 ', 'Working for '), timer(y.start), o.tokens ? ' · ' + spent(o.tokens) : ''] : [ms(y.end) > ms(y.start) ? t('用时 ', 'Took ') + span(ms(y.end) - ms(y.start)) : '', did.length ? t(`${did.length} 步`, `${did.length} step${did.length > 1 ? 's' : ''}`) : '', helpers ? t(`${helpers} 个帮手`, `${helpers} helper${helpers > 1 ? 's' : ''}`) : '', spent(o.tokens)].filter(Boolean).join(' · ') || t('过程', 'What it did'));
    this.unfold();
    const kids = o.live && x.status.children;
    setFold(this.tail, o.live && (going < 0 || kids || now.slow));
    if (o.live) {
      this.now.classList.toggle('need', now.s === 'blocked' || !!now.slow);
      paint(this.sig, now.s === 'working' ? mark('working', '', x.agent) : mark(now.s === 'blocked' ? 'blocked' : 'idle'));
      swap(this.what, now.slow || x.compacting ? now.text : now.s === 'working' ? (o.fresh || going < 0 ? x.status.msg || t('正在工作', 'Working') : t('同时在工作', 'Also at work')) : now.s === 'blocked' ? stateText(x) : now.text);
      this.extra.textContent = kids ? t(`${kids} 个子代理`, `${kids} subagent${kids > 1 ? 's' : ''}`) : '';
    }
    const by = () => h('div', { className: 'by' }, h('span', {}, agentName(y.agent) + (y.model ? ' · ' + modelLabel(y.agent, y.model) : '')), y.end ? h('span', {}, when(y.end)) : '', button('copy', t('复制', 'Copy'), (e) => act(e.currentTarget, () => navigator.clipboard.writeText(y.answer), t('已复制', 'Copied'))));
    // The lead of a team ends with a report. What it says before that is none.
    const report = helpers > 0 && !x.parent && !y.unfinished && !o.busy;
    const cont = () => h('button', { type: 'button', className: 'btn', onclick: (e) => act(e.currentTarget, () => talk.say(t('请从停下的地方继续，做完后给我最终答复。', 'Go on where you stopped, and give me the final answer when it is done.'))) }, t('让它继续', 'Let it go on'));
    const cut = () => h('div', { className: 'cut1' }, h('span', { className: 'dim' }, t('它停在这里，还没有给出最终答复。', 'It stopped here and has not given its final answer.')), cont());
    keep(this.out, o.live ? [] : y.failed ? [['bad', y.failed + y.limit + o.end + y.answer + lang, () => h('div', { className: 'an' }, y.answer ? markdown(y.answer, h) : '', h('div', { className: 'cut1' }, h('span', {}, h('span', { className: 'red' }, y.limit ? t('额度用完了，没有做完。', 'Its plan is used up, so this is not finished.') : t('出错了，没有做完。', 'It failed, so this is not finished.')), ' ', h('span', { className: 'dim' }, y.failed)), o.end ? cont() : ''))]] : y.unfinished && o.end ? [['cut', y.answer + lang, () => h('div', { className: 'an' }, y.answer ? markdown(y.answer, h) : '', cut())]] : y.answer ? [['an', y.answer + report + lang, () => { const md = markdown(y.answer, h); [...md.children].forEach((c, k) => c.style.setProperty('--k', Math.min(k, 6))); return h('div', { className: report ? 'an rep1' : 'an' }, report ? h('h2', {}, t('任务报告', 'Report')) : '', md, by()); }]]
      : [['no', String(o.halted) + o.end + lang, () => h('p', { className: 'dim' }, o.end && o.halted ? t('你停止了这次回答。', 'You stopped this answer.') : o.end ? '' : t('没有回答。', 'No answer.'))]]);
    return this.el;
  }
}
const bubble = (text, byLead, note) => { const el = h('div', { className: 'you' + (byLead ? ' bylead' : '') }, byLead ? h('span', { className: 'fr' }, agentIcon(byLead.agent), byLead.parent ? roleName(byLead) : t('负责人', 'Lead')) : '', text); return note == null ? el : h('div', { className: 'youw' }, el, note ? h('span', { className: 'dim yst' }, note) : ''); };

// eventRow is a line about what went on between two agents, or between the user
// and an agent in the middle of its work.
function eventRow(r, y, x, live) {
  const who = (r.who || []).map((id) => state.terminals.find((z) => z.id === id)).filter(Boolean), gut = h('span', { className: 'gut' }, offset(r.at, y.start)), colon = lang === 'zh' ? '：' : ': ';
  const line = (cls, ...kids) => h('div', { className: 'evr ' + cls }, gut, h('span', { className: 'evb' }, kids));
  const text = (cls = '') => (r.text ? h('span', { className: 'el evt ' + cls, title: r.text }, r.text) : '');
  const boss = x.parent && (state.terminals.find((z) => z.id === x.parent) || { agent: 'claude' });
  if (r.kind === 'heard' && boss?.log?.some((e) => e.kind === 'tell' && e.helper === x.id && sameText(e.text, r.text))) return bubble(r.text, boss);
  if (r.kind === 'heard') return bubble(r.text, '', x.parent ? t('已送达', 'Delivered') : '');
  const ruled = { allow: t('你允许了', 'You allowed'), always: t('你以后都允许', 'You always allow'), deny: t('你拒绝了', 'You denied'), answer: t('你回答了', 'You answered'), auto: t('自动允许了', 'Allowed by itself'), 'lead-allow': t('负责人允许了', 'The lead allowed'), 'lead-deny': t('负责人拒绝了', 'The lead denied') }[r.kind];
  if (ruled) return line('rc1', icon(/deny$/.test(r.kind) ? 'x' : 'kept'), h('span', { className: 'dim' }, ruled + (r.with === 'phone' ? t('（手机）', ' on the phone') : '')), r.kind === 'answer' ? text() : h('code', { className: 'el', title: r.text }, r.text));
  if (r.kind === 'compact') {
    const [from, to] = r.text.split(' ').map(Number);
    return line('', who.length && !r.mine ? who.map(chip) : '', h('span', { className: 'dim' }, t('上下文压缩好了', 'Context summarized') + (from && to && to < from ? ` ${short(from)} → ${short(to)}` : '')));
  }
  if (r.kind === 'compact-failed') return line('', who.length && !r.mine ? who.map(chip) : '', h('span', { className: 'dim' }, t('没有压缩上下文', 'Context not summarized') + colon + explain(r.text)));
  if (r.mine) {
    const lead = state.terminals.find((z) => z.id === x.parent) || { agent: 'claude' };
    if (r.kind === 'you') return bubble(r.text, '', !live ? t('它没有读到这句', 'It did not read this') : x.agent === 'antigravity' ? t('它做完手上的事就会看到', 'It reads this when its current work is done') : t('它做完这一步就会看到', 'It reads this after its current step'));
    if (r.kind === 'you-reply') return bubble(r.text);
    if (r.kind === 'reply' || r.kind === 'more') return bubble(r.text, lead);
    if (r.kind === 'tell') return bubble(r.text, lead, !live ? t('它没有读到这句', 'It did not read this') : t('它做完这一步就会看到', 'It reads this after its current step'));
    if (r.kind === 'stop') return line('', h('span', {}, t('负责人叫停了它', 'The lead stopped it') + (r.text ? colon : '')), text('dim'));
    if (r.kind === 'ask') return line(live && x.question ? 'wait1' : '', h('span', {}, t('问负责人', 'Asks the lead') + colon), h('b', { className: 'el', title: r.text }, r.text));
    return line('', h('span', {}, t('负责人取回了文件', 'The lead took the files')), text('dim'));
  }
  if (r.kind === 'look') return line('rc1', icon('kept'), h('span', { className: 'dim' }, t('看了成品', 'Looked at')), h('code', { className: 'el', title: r.text }, r.text));
  if (r.kind === 'record') return line('rc1', icon('kept'), h('span', { className: 'dim' }, t('写好了项目记录', 'Wrote the project record')), h('span', { className: 'el dim', title: r.text }, r.text));
  if (r.kind === 'check') return line('bad1', h('span', {}, t('检查没有通过，已退回去改', 'The check failed, sent back to put it right')), h('code', { className: 'el', title: r.text }, r.text));
  if (r.kind === 'gate') return line('', h('span', { className: 'dim' }, t('还没做完，已退回继续', 'Not finished, sent back to go on')));
  const took = () => { const z = who[0] && talks.get(who[0].id)?.turns?.findLast((q) => ms(q.start) <= ms(r.at)); return z && ms(z.end) > ms(z.start) ? h('span', { className: 'took' }, span(ms(z.end) - ms(z.start))) : ''; };
  // chosen reads a model and why it was chosen: "claude-haiku-5-5 only looks things up".
  const chosen = (s) => { const [id, ...why] = s.split(' '), agent = who[0]?.agent; return [id === 'default' ? usualModel(agent) || t('默认型号', 'default model') : modelLabel(agent, id), why.join(' ')]; };
  const chips = who.length ? who.map(chip) : h('b', {}, t('帮手', 'Helper'));
  switch (r.kind) {
    case 'start': return line('', t('启动', 'Started'), chips, r.with ? h('span', { className: 'el dim', title: r.text }, chosen(r.with).join(' · ')) : text('dim'));
    case 'model': { const [name, why] = chosen(r.text); return line('', chips, t('换成 ', 'goes on with ') + name, h('span', { className: 'el dim' }, why)); }
    case 'ask': return line('ask1' + (r.reply ? ' ok' : ''), chips, h('span', {}, t('提问', 'asks') + colon), text(), r.reply ? h('span', { className: 'el re1', title: r.reply }, (r.byUser ? t('你答', 'You') : t('答', 'Answer')) + colon + r.reply) : '');
    case 'done': { const el = line('res', chips, t('交回结果', 'reports'), text()); el.append(took()); return el; }
    case 'failed': return r.text === 'The user has stopped it' ? line('', t('你停止了', 'You stopped'), chips) : r.text === 'Tengen was closed while it worked' ? line('bad1', chips, t('工作时 Tengen 被关闭了，还没有交接', 'had not finished when Tengen was closed')) : r.text === 'the user went back to an earlier moment' ? line('', chips, h('span', { className: 'dim' }, t('退回时停下了，还没有做完', 'was stopped when you went back, and is not finished'))) : line('bad1', chips, r.with === 'limit' ? t('额度用完了，没有做完', 'ran out of its plan') : t('没有完成', 'did not finish'), text());
    case 'tell': return line('', t('告诉', 'Told'), chips, colon, text());
    case 'stop': return line('', t('叫停了', 'Stopped'), chips, r.text ? colon : '', text('dim'));
    case 'merge': return line('', t('取回', 'Took over'), chips, t('的文件', 'files') + colon, text('dim'));
    case 'decide-allow': case 'decide-deny': return line('', r.kind === 'decide-deny' ? t('没有批准', 'Denied') : t('批准', 'Allowed'), chips, h('code', { className: 'el', title: r.text }, r.text));
    case 'you': return line('', t('你对', 'You to'), chips, (lang === 'zh' ? '说' : '') + colon, text());
    case 'you-more': return line('', t('你让', 'You gave'), chips, t('接着做', 'more to do') + colon, text());
    case 'redo': return line('', t('你让', 'You had'), chips, t('重做', 'begin again'), r.text ? colon : '', text());
    case 'resume': return line('', chips, h('span', {}, t('从头重做手上的活', 'begins its task again')));
    case 'redo-undone': return line('', t('你恢复了', 'You brought back the earlier result of'), chips, t('重做之前的成果', ''));
    default: return line('', r.kind === 'more' ? t('追加给', 'Told') : t('回复', 'Answered'), chips, colon, text());
  }
}

// accept applies a result. If the project has a check that fails, the user is asked.
async function accept(w, b, talk, anyway = false) {
  const out = await act(b, () => api('POST', `/workspaces/${w.id}/accept`, { anyway }));
  if (!out) return false;
  if (!out.accepted) { checkDialog(out.workspaceId ? wsOf(out.workspaceId) : w, out.check, talk); return false; }
  toast(t('已采用', 'Applied') + (repoOf(w)?.noRecord ? '' : t('，并记进项目记录', ' and noted in the project record')));
  return true;
}
function checkDialog(w, c, talk) {
  const applied = w.accepted && !talk.files.length, busy = look(talk.x) === 'working';
  const fix = h('button', { type: 'button', className: 'btn p', onclick: async (e) => { if (await act(e.currentTarget, () => talk.say(t('项目的检查没有通过，请找出原因并改好，不要为了通过而改动检查本身。', 'The check of the project failed. Find out why and put it right, without changing the check itself to make it pass.') + '\n\n`' + c.command + '`\n\n' + (c.output || '').slice(-1500)))) d.close(); } }, t('让 AI 改好', 'Let the agent fix it'));
  const go1 = h('button', { type: 'button', className: 'btn', onclick: async (e) => { if (await accept(wsOf(w.with) || w, e.currentTarget, talk, true)) d.close(); } }, t('仍然采用', 'Apply anyway'));
  const d = dialog((wsOf(w.with) || placesOf(w).length > 1 ? placeOf(repoOf(w)) + t('：', ': ') : '') + (c.ok ? t('检查通过', 'The check passed') : t('检查没有通过', 'The check failed')), [
    h('p', { className: 'dim' }, c.ok ? t('Tengen 在这个对话的副本里运行了项目的检查命令。', 'Tengen has run the check of the project in the copy of this conversation.') : c.code === 127 || c.code === 126 ? t('没有找到检查命令要用的程序，所以没法检查。请先在电脑上装好它，或在文件夹的设置里改检查命令。', 'The program that the check needs was not found. Install it, or change the check in the settings of the folder.') : c.code < 0 ? t('检查没能正常结束。', 'The check did not end by itself.') : applied ? t('这个结果已经采用了，可以撤销，或让 AI 改好再采用。', 'This result is applied already. Undo it, or let the agent fix it and apply that.') : t('这次没有采用，原来的文件没有变。', 'Nothing was applied, and your files are as they were.')),
    h('p', {}, h('code', {}, c.command), h('span', { className: 'dim' }, ' ', span(c.seconds * 1000))),
    c.output ? h('pre', { className: 'chko' }, c.output) : '',
    c.ok ? '' : h('div', { className: 'ops end' }, applied ? '' : go1, busy || c.code === 127 || c.code === 126 ? '' : fix)], '', null, 'wide');
  const pre = d.querySelector('.chko'); if (pre) pre.scrollTop = pre.scrollHeight;
}
function undoDialog(w) {
  const all = placesOf(w).filter((p) => p.applied?.length), last = all.map((p) => p.applied.at(-1)).sort((a, b) => ms(b.at) - ms(a.at))[0], both = all.filter((p) => ms(p.applied.at(-1).at) === ms(last.at)), from = both.length > 1 ? both.map((p) => placeOf(repoOf(p))).join(t('、', ', ')) : goal(both[0]);
  dialog(t('撤销这次采用？', 'Undo what was applied?'), [h('p', { style: 'margin:0' }, t(`会把 ${clock(last.at)} 采用的改动从${/^\w/.test(from) ? ' ' : ''}${from}${/\w$/.test(from) ? ' ' : ''}里拿出来，之后的其他改动会保留。这个对话里的文件还在，改好后可以再采用。`, `Takes what was applied at ${clock(last.at)} out of ${from}. Other changes since then stay. The files of this conversation are there still and can be applied again.`))],
    t('撤销采用', 'Undo'), (b) => act(b, () => api('POST', `/workspaces/${w.id}/undo`), t('已撤销', 'Taken back')));
}

// ---------- GitHub ----------

// A repository can be on GitHub as well. Whether there is something new is only
// looked at when it matters, and only the user updates and uploads.
const syncOf = (r) => (r && !r.folder && !r.scratch && state.sync?.[r.id]) || null;
const looked = new Map(); // when the page has asked, by repository
function lookAt(r) {
  if (!r || r.folder || r.scratch || Date.now() - (looked.get(r.id) || 0) < 60000) return;
  looked.set(r.id, Date.now());
  api('POST', `/repos/${r.id}/look`).catch(() => {});
}
// A folder is called after its repository on GitHub, unless two have the same.
const placeOf = (r) => { const s = r && state.sync?.[r.id]; return !r ? '' : s?.page && !state.repos.some((o) => o !== r && state.sync?.[o.id]?.page === s.page) ? s.name.split('/').pop() : r.name; };
// A folder of the user's own stays one, though it may be on GitHub as well.
const repoSign = (r) => (r?.got ? 'github' : 'fold'), repoIcon = (r) => icon(repoSign(r));
const repoFull = (r) => { const s = state.sync?.[r.id], [owner, name] = s?.page ? s.name.split('/') : []; return name ? [h('span', { className: 'dim' }, owner + '/'), name, name === r.name ? '' : h('span', { className: 'dim' }, '  ' + r.name)] : r.name; };
// syncWord says in a word what is up between here and there; nothing if all is well.
const syncWord = (s) => (['gone', 'nobase'].includes(s.error?.code) ? t('分支改了名', 'Branch renamed') : !s.name ? '' : s.up && s.down ? t('两边都改过', 'Both changed') : s.up && !s.aside ? t('没上传', 'Not uploaded') : s.down ? t('有更新', 'Update') : s.error ? (['login', 'nologin', 'key'].includes(s.error.code) ? t('要登录', 'Sign in') : t('连不上', 'Not reachable')) : '');
const hosted = (s) => (s.page ? 'GitHub' : s.name);
const commits = (n) => t(`${n} 个提交`, `${n} commit${n > 1 ? 's' : ''}`);
const signIn = (r) => h('button', { type: 'button', className: 'link1', onclick: (e) => act(e.currentTarget, async () => { const s = await api('POST', `/repos/${r.id}/look`, { ask: true }); if (s.error) throw s.error; }) }, t('登录', 'Sign in'));
const updateIt = (r, cls) => h('button', { type: 'button', className: cls, onclick: (e) => act(e.currentTarget, () => api('POST', `/repos/${r.id}/update`), t('已更新到最新', 'Up to date now')) }, t('更新', 'Update'));

// followIt goes on with the name that a branch has now, here or there.
const followIt = (r, e, cls) => (e.detail ? h('button', { type: 'button', className: cls, onclick: (ev) => act(ev.currentTarget, async () => { const s = await api('POST', `/repos/${r.id}/follow`, { to: e.detail }); if (s.error) throw s.error; }, t(`以后用 ${e.detail}`, `Uses ${e.detail} from now on`)) }, t(`改用 ${e.detail}`, `Use ${e.detail}`)) : '');

// syncLines say on the page for a new conversation what an agent would not know.
function syncLines(r, named) {
  const s = syncOf(r), out = [], own = named ? h('b', {}, placeOf(r)) : '';
  if (!s) return out;
  if (['gone', 'nobase'].includes(s.error?.code)) return [h('p', {}, own, h('span', {}, syncWords(s.error)), followIt(r, s.error, 'link1'))];
  const latest = (s.downs || []).map((c) => c.subject).join('\n');
  if (s.down && s.up) out.push(h('p', { title: latest }, own, h('span', {}, t(`${hosted(s)} 和你的电脑上都有新的提交（${s.down} 个和 ${s.up} 个），这次先用电脑上的。`, `Both ${hosted(s)} and your computer have new commits (${s.down} and ${s.up}). This uses those on your computer.`))));
  else if (s.down) out.push(h('p', { title: latest }, own, h('span', {}, t(`${hosted(s)} 上有 ${s.down} 个新提交。不更新就用电脑上的开始。`, `${s.down} new commit${s.down > 1 ? 's' : ''} on ${hosted(s)}. Without an update this starts from what is on your computer.`)), updateIt(r, 'link1')));
  else if (s.error) out.push(h('p', { title: s.error.detail || '' }, own, h('span', { className: 'dim' }, s.error.code === 'login' ? t(`登录后才能检查 ${hosted(s)} 上有没有更新。`, `Sign in to see whether there is something new on ${hosted(s)}.`) : t(`没能检查 ${hosted(s)} 上有没有更新，先用电脑上的。`, `Could not see whether there is something new on ${hosted(s)}.`)), s.error.code === 'login' ? signIn(r) : ''));
  if (s.unsaved) out.push(h('p', {}, own, h('span', {}, t(`有 ${s.unsaved} 个文件的修改还没提交，AI 看不到它们。`, `${s.unsaved} file${s.unsaved > 1 ? 's have' : ' has'} changes that are not committed. Agents do not see them.`))));
  return out;
}

// notNow keeps for which state the user wants to upload later.
const notNow = (id, head) => { const all = JSON.parse(localStorage.later || '{}'); if (head !== undefined) localStorage.later = JSON.stringify({ ...all, [id]: head }); return all[id]; };

// uploadCard asks whether to upload what was applied. w is the conversation it
// came from, if it is asked there.
function uploadCard(r, w, done) {
  const s = syncOf(r), n = s.up, main = s.branch, over = hosted(s), undone = w?.undone === s.head;
  const say = h('p', { className: 'amb', hidden: true });
  const send = (aside) => async (e) => {
    const b = e.currentTarget, all = [...b.closest('.ops').querySelectorAll('button')], was = b.textContent;
    all.forEach((x) => { x.disabled = true; }); b.textContent = t('正在上传…', 'Uploading…'); say.hidden = true;
    try {
      await api('POST', `/repos/${r.id}/upload`, { head: s.head, aside });
      toast(aside ? t('已放到新分支', 'It is on a branch of its own now') : t(`已上传到 ${over} 的 ${main}`, `Uploaded to ${main} on ${over}`));
      done?.();
    } catch (x) {
      say.hidden = false;
      say.replaceChildren(x.code ? syncWords(x) : explain(x.message));
      if (x.code === 'behind') { looked.delete(r.id); lookAt(r); }
      if (x.code === 'login') say.append(' ', signIn(r));
      if (x.code === 'gone') say.append(' ', followIt(r, x, 'link1'));
    }
    all.forEach((x) => { x.disabled = false; }); b.textContent = was;
  };
  const others = (s.of || []).filter((id) => id !== w?.id).map((id) => wsOf(id)?.name).filter(Boolean);
  const facts = [s.files ? t(`改了 ${s.files} 个文件`, `${s.files} file${s.files > 1 ? 's' : ''} changed`) : t('文件没有变化', 'No file is different'), w?.check?.ok ? t('检查通过', 'check passed') : ''].filter(Boolean).join(t('，', ', '));
  return h('div', { className: 'share up1' },
    h('header', {}, h('b', {}, t(`上传到 ${over}`, `Upload to ${over}`)), s.to ? h('span', { className: 'dim' }, s.to) : s.page ? h('a', { className: 'dim', href: s.page, target: '_blank', rel: 'noopener' }, s.name) : ''),
    undone ? h('p', {}, t(`已经撤销，但 ${over} 上还是撤销前的内容。上传后那里也会撤销。`, `It is taken back here, but ${over} still has it. Upload this to take it back there too.`)) : '',
    h('ul', {}, (s.ups || []).map((c) => h('li', {}, h('span', { className: 'el g1' }, c.subject), h('time', { className: 'dim' }, when(c.at)))), n > (s.ups || []).length ? h('li', { className: 'dim' }, t(`还有 ${n - s.ups.length} 个更早的`, `and ${n - s.ups.length} earlier`)) : ''),
    h('p', { className: 'dim' }, facts + t('。如果仓库是公开的，上传后谁都能看到。', '. In a public repository anybody can see it.')),
    w && others.length ? h('p', { className: 'dim' }, alsoWords(others)) : '',
    s.secrets ? h('p', { className: 'amb' }, t(`里面有可能放着密码的文件：${s.secrets.join('、')}。先确认能不能公开。`, `Some files may have passwords in them: ${s.secrets.join(', ')}. Make sure that others may see them.`)) : '',
    s.buried ? h('p', { className: 'amb' }, t(`这些文件可能放着密码，后来删掉了，但上传后别人仍能在历史里看到：${s.buried.join('、')}。`, `These files may have passwords in them. They were deleted, but anybody can still read them in the history once this is uploaded: ${s.buried.join(', ')}.`)) : '',
    s.here ? h('p', { className: 'dim' }, t(`电脑上的 ${s.here} 对应那里的 ${main}。`, `${s.here} on this computer goes to ${main} there.`)) : '',
    s.down ? h('p', { className: 'amb' }, t(`${over} 上也有 ${s.down} 个新提交，两边都改过，不能直接上传到 ${main}。可以先放到新分支，两边都不会丢。`, `${over} has ${s.down} new commits too, so this cannot go to ${main} directly. On a branch of its own nothing is lost on either side.`)) : '',
    say,
    h('footer', {}, h('span', { className: 'g1' }), h('div', { className: 'ops' },
      w ? h('button', { type: 'button', className: 'btn', onclick: () => { notNow(r.id, s.head); done?.(); render(); } }, t('暂不上传', 'Not now')) : '',
      h('button', { type: 'button', className: 'btn' + (s.down ? ' p' : ''), title: t('不影响 ' + main + '，之后在 GitHub 上看过再合进去', 'Leaves ' + main + ' alone until it is merged on GitHub'), onclick: send(true) }, t('先放到新分支', 'To a new branch')),
      s.down ? '' : h('button', { type: 'button', className: 'btn p', onclick: send(false) }, t(`上传到 ${main}`, `Upload to ${main}`)))));
}
const alsoWords = (names) => t(`还包括另外 ${names.length} 个对话采用的改动：${names.slice(0, 3).map((n) => `“${n}”`).join('、')}${names.length > 3 ? ' 等' : ''}。`, `This has what was applied from ${names.length} other conversation${names.length > 1 ? 's' : ''} too: ${names.slice(0, 3).map((n) => `“${n}”`).join(', ')}.`);

// uploadAll is for what was applied to several repositories. Each is uploaded by
// itself, so that one can be done while another one is not.
function uploadAll(up) {
  const say = new Map(), went = new Set(), el = h('div', { className: 'share up1 upall' });
  let busy = false;
  const send = (list, aside) => async () => {
    busy = el.begun = true;
    for (const { r, s: seen } of list) {
      const s = syncOf(r) || seen;
      if (went.has(r.id)) continue;
      say.set(r.id, { busy: true }); draw();
      try { await api('POST', `/repos/${r.id}/upload`, { head: s.head, aside }); went.add(r.id); say.delete(r.id); } catch (e) { say.set(r.id, { e }); if (e.code === 'behind') { looked.delete(r.id); lookAt(r); } }
      draw();
    }
    busy = false; draw();
    if (went.size) toast(aside ? t('已放到新分支', 'It is on a branch of its own now') : t(`已上传 ${went.size} 个仓库`, `Uploaded ${went.size} repositor${went.size > 1 ? 'ies' : 'y'}`));
  };
  const row = (x) => {
    const { w, r, s } = x, now = say.get(r.id), e = now?.e, others = (s.of || []).filter((id) => id !== w.id).map((id) => wsOf(id)?.name).filter(Boolean), ways = s.down ? true : false;
    const right = went.has(r.id) ? [icon('kept'), h('span', {}, t('已上传', 'Uploaded'))] : now?.busy ? h('span', { className: 'dim' }, t('正在上传…', 'Uploading…')) : s.aside ? h('span', { className: 'dim' }, t('已在新分支', 'On a branch')) : e ? [h('span', { className: 'red' }, t('没传上', 'Not uploaded')), h('button', { type: 'button', className: 'btn', disabled: busy, onclick: send([x], ways) }, t('重试', 'Try again'))] : [h('span', { className: 'dim' }, s.down ? t('两边都改过', 'Both changed') : t('没上传', 'Not uploaded')), h('button', { type: 'button', className: 'link1', disabled: busy, onclick: send([x], ways) }, ways ? t('放到新分支', 'To a new branch') : t('只传这个', 'Only this one'))];
    return h('div', { className: 'ur1', 'data-id': r.id }, h('div', {}, repoIcon(r), s.page ? h('a', { href: s.page, target: '_blank', rel: 'noopener', className: 'el' }, h('b', {}, placeOf(r))) : h('b', { className: 'el' }, placeOf(r)), h('span', { className: 'dim el' }, [s.files ? t(`${s.files} 个文件`, `${s.files} files`) : '', t(`到 ${s.branch}`, `to ${s.branch}`)].filter(Boolean).join(t('，', ', '))), h('span', { className: 'g1' }), right),
      e ? h('p', { className: 'amb' }, e.code ? syncWords(e) : explain(e.message), e.code === 'login' ? [' ', signIn(r)] : '') : '', went.has(r.id) ? '' : [others.length ? h('p', { className: 'dim' }, alsoWords(others)) : '',
        s.secrets ? h('p', { className: 'amb' }, t(`有可能放着密码的文件：${s.secrets.join('、')}。`, `Files that may have passwords in them: ${s.secrets.join(', ')}.`)) : '', s.buried ? h('p', { className: 'amb' }, t(`删掉了，但历史里还能看到：${s.buried.join('、')}。`, `Deleted, but still in the history: ${s.buried.join(', ')}.`)) : '', w.undone === s.head ? h('p', { className: 'dim' }, t('这是撤销，那里还是撤销前的内容。', 'This takes back what is there.')) : '']);
  };
  const draw = () => {
    const left = up.filter(({ r, s }) => !went.has(r.id) && !s.aside), direct = left.filter(({ s }) => !s.down);
    el.replaceChildren(h('header', {}, h('b', {}, t('上传到 GitHub', 'Upload to GitHub')), h('span', { className: 'dim' }, t('每个仓库分别上传。公开的仓库，上传后谁都能看到。', 'Each repository by itself. In a public one anybody can see it.'))), ...up.map(row),
      left.length ? h('footer', {}, h('span', { className: 'g1' }), h('div', { className: 'ops' }, h('button', { type: 'button', className: 'btn q', disabled: busy, onclick: () => { for (const { r, s } of left) notNow(r.id, s.head); render(); } }, t('暂不上传', 'Not now')), h('button', { type: 'button', className: 'btn', disabled: busy, onclick: send(left, true) }, t('都放到新分支', 'All to new branches')),
        direct.length ? h('button', { type: 'button', className: 'btn p', disabled: busy, onclick: send(direct, false) }, direct.length > 1 ? t(`上传 ${direct.length} 个仓库`, `Upload ${direct.length} repositories`) : t(`上传 ${placeOf(direct[0].r)}`, `Upload ${placeOf(direct[0].r)}`)) : '')) : '');
  };
  draw();
  return el;
}
const compareLink = (s) => (s.page ? `${s.page}/compare/${encodeURIComponent(s.branch)}...${s.aside.split('/').map(encodeURIComponent).join('/')}?expand=1` : '');
const asideLine = (s) => h('p', { className: 'dim aside1' }, t(`已放到 ${hosted(s)} 的新分支 ${s.aside}，还没进 ${s.branch}。`, `It is on the branch ${s.aside} of ${hosted(s)}, not in ${s.branch} yet.`), s.page ? [' ', h('a', { href: compareLink(s), target: '_blank', rel: 'noopener' }, t('去 GitHub 合并', 'Merge it on GitHub'))] : '');

// syncDialog shows the same for a folder, at any time.
function syncDialog(r) {
  const body = h('div', { className: 'sync1' }), d = dialog(r.name, [body], '', null, 'wide');
  let key, direct;
  const draw = () => {
    const s = syncOf(r), now = JSON.stringify([s, lang, direct]);
    if (!d.open || key === now) return;
    key = now;
    if (s?.error?.code === 'nobase') return body.replaceChildren(h('p', {}, syncWords(s.error)), h('div', { className: 'ops' }, followIt(r, s.error, 'btn p')));
    if (!s || !s.name) return body.replaceChildren(h('p', { className: 'dim' }, s ? t('这个仓库只在你的电脑上，没有对应的 GitHub 仓库。', 'This repository is only on your computer.') : t('正在检查…', 'Looking…')));
    const again = h('button', { type: 'button', className: 'btn', onclick: (e) => act(e.currentTarget, async () => { const x = await api('POST', `/repos/${r.id}/look`, { ask: true }); if (x.error) throw x.error; }) }, s.error?.code === 'login' ? t('登录', 'Sign in') : t('检查更新', 'Check for updates'));
    body.replaceChildren(...[
      s.down && !s.up ? h('div', { className: 'share up1' }, h('header', {}, h('b', {}, t(`${hosted(s)} 上有 ${s.down} 个新提交`, `${s.down} new on ${hosted(s)}`))), h('ul', {}, s.downs.map((c) => h('li', {}, h('span', { className: 'el g1' }, c.subject), h('time', { className: 'dim' }, when(c.at))))), h('footer', {}, h('span', { className: 'g1 dim' }, t('只会加上新的内容，不会动你没提交的修改。', 'Adds what is new. Changes that are not committed stay as they are.')), updateIt(r, 'btn p'))) : '',
      s.up && s.aside && !direct ? h('div', {}, asideLine(s), s.down ? '' : h('button', { type: 'button', className: 'link1', onclick: () => { direct = true; draw(); } }, t(`直接上传到 ${s.branch}`, `Upload to ${s.branch} directly`))) : s.up ? uploadCard(r, null, () => {}) : '',
      !s.up && !s.down ? h('p', {}, s.error ? [syncWords(s.error), s.error.code === 'gone' ? [' ', followIt(r, s.error, 'link1')] : ''] : t('电脑上的和 ' + hosted(s) + ' 上的一样。', 'Your computer and ' + hosted(s) + ' have the same.')) : s.error ? h('p', { className: 'dim' }, syncWords(s.error), s.error.code === 'gone' ? [' ', followIt(r, s.error, 'link1')] : '') : '',
      h('div', { className: 'ops' }, again, s.at ? h('span', { className: 'dim' }, t(`${when(s.at)} 检查过`, `Checked ${when(s.at)}`)) : ''),
    ].filter(Boolean));
  };
  looked.delete(r.id); lookAt(r); draw();
  const timer = setInterval(draw, 400);
  d.addEventListener('close', () => clearInterval(timer));
}

// Talk is one conversation on the page: with the agent the user started, or
// with one of the helpers.
class Talk {
  constructor(m) {
    this.ws = m.ws;
    this.child = m.child;
    this.head = h('header', { className: 'ph' });
    this.thread = h('div', { className: 'th' });
    this.scroll = h('div', { className: 'bd talkbd', tabIndex: 0, role: 'region' }, this.thread);
    const wrap = h('div', { className: 'sc' }, this.scroll);
    this.follow = new Follow(this.scroll, this.thread, (n) => [icon('down1'), h('span', {}, n ? t(`${n} 条新内容`, `${n} new`) : t('回到最新', 'To the latest'))]);
    this.slot = h('div', { className: 'slot' });
    this.calls = h('div', { className: 'calls' });
    this.queue = h('div', { className: 'queue' });
    this.asks = h('div', { className: 'asks' });
    this.box = new Box(() => this.send(), 1);
    this.box.words = () => this.words();
    this.box.people = (word) => this.people(word);
    this.box.orders = () => { const to = this.box.to, whom = to?.member ? state.terminals.find((z) => z.id === to.member) : to ? null : this.x; return ordersOf(whom, whom === this.x && !this.child ? this : null); };
    this.write = fold(true, this.box.el);
    this.foot = h('div', { className: 'cp' + (this.child ? ' slim' : '') }, this.calls, this.queue, this.asks, this.write);
    this.chat = h('div', { className: 'face chat' }, wrap, this.foot);
    this.strip = h('div', { className: 'fb', role: 'tablist' });
    this.host = h('div', { className: 'host' });
    this.preview = new Browser(this.ws);
    this.diff = new Repos(this.ws);
    this.flow = new Flow();
    this.panel = h('div', { className: 'panel' }, this.strip, this.host, this.preview.el, this.diff.el);
    this.split = h('div', { className: 'split' }, this.chat, this.panel);
    this.el = h('section', { className: 'talk', 'data-id': m.key }, this.head, this.split);
    this.turns = null; // null until the first load
    this.files = []; // of all repositories; each knows its workspace
    this.open = new Map(); // which parts the user has folded or unfolded
    this.sent = null; // a message the agent has not written down yet
  }

  async load() {
    if (this.loading) { this.again = true; return; } // or what has come since it began would be missed
    if (removing.has(this.ws) || removing.has(wsOf(this.ws)?.parent) || !wsOf(this.ws) || this.child && !state.terminals.some((x) => x.id === this.child)) return;
    this.loading = true;
    const who = this.child && state.terminals.find((x) => x.id === this.child);
    const places1 = this.child ? [wsOf(this.ws)] : placesOf(wsOf(this.ws));
    const [turns, ...diffs] = await Promise.all([
      this.child ? api('GET', `/terminals/${this.child}/result`).then((l) => l.map((y) => ({ ...y, agent: who.agent, terminal: who.id })), () => this.turns) : api('GET', `/workspaces/${this.ws}/chat`).catch(() => this.turns),
      ...places1.map((w) => api('GET', `/workspaces/${w.id}/diff`).catch(() => null)),
    ]);
    this.loading = false;
    if (this.again) { this.again = false; setTimeout(() => this.load()); }
    this.turns = turns;
    if (this.sent && turns && (turns.length > this.sent.after || turns.at(-1)?.steps?.some((p) => p.kind === 'you' && sameText(p.text, this.sent.text)))) this.sent = null;
    if (diffs.every(Boolean)) {
      this.files = diffs.flatMap((diff, i) => diff.files.map((f) => ({ ws: places1[i].id, path: f.path, status: f.status, added: f.added, removed: f.removed, binary: f.binary })));
      this.files.stamp = JSON.stringify(diffs.map((d, i) => [places1[i].id, d.files.map((f) => [f.path, f.status, f.added, f.removed, brief(JSON.stringify(f.hunks))])])) + (diffs.some((d) => d.files.some((f) => f.binary)) ? Date.now() : '');
      diffs.forEach((d, i) => this.diff.set(places1[i].id, d));
    }
    render();
  }

  // words are what the user may want to write again: earlier messages, the names
  // of the helpers, and files.
  words() {
    const lead = this.child ? topOf(this.x) : this.x, files = [...this.files, ...(talks.get(lead?.workspaceId)?.files || [])].map((f) => f.path);
    return [...new Set([...(this.turns || []).filter((y) => !isWake(y.ask)).map((y) => plain(y.ask)).filter((s) => s.length < 200).reverse(), ...(lead ? crewOf(lead).map(({ y }) => y.name || '') : []), ...files, ...files.map((f) => f.split('/').pop())])].filter(Boolean);
  }

  get choice() {
    const x = this.x;
    // Gemini CLI is no longer offered; its conversations go on with its successor.
    return this.picked || (x.agent === 'gemini' && !state.agents.some((a) => a.id === 'gemini') ? { agent: 'antigravity', model: '', plan: false } : { agent: x.agent, model: x.model || '', plan: !!x.planning });
  }

  async send() {
    let { to, text } = this.box.letter;
    const m = text.match(/^[/／]([\w-]+)(?:\s+([\s\S]*))?$/), whom = to?.member ? state.terminals.find((z) => z.id === to.member) : to ? null : this.x;
    const order = m && ordersOf(whom, whom === this.x && !this.child ? this : null).find((p) => p.name === m[1].toLowerCase()), rest = m?.[2]?.trim() || '';
    if (order?.more && !rest) return toast(order.more, true);
    if (order?.run || order?.end && /^clear$/i.test(rest)) {
      const done = await act(null, async () => (order.run ? order.run(rest) : order.end()));
      if (done === 'kept') return;
      if (done) { this.box.value = ''; this.box.address(null); if (order.shows) { this.follow.back(); if (whom !== this.x && whom.parent) openHelper(whom.id); } render(); }
      return;
    }
    if (order) text = `/${order.name}${rest || order.usual ? ' ' + (rest || order.usual) : ''}`;
    if (/^／\w/.test(text)) text = '/' + text.slice(1);
    const named = mentioned(text, this.people('*'));
    // With more than one name the lead hands out the parts.
    if (!this.child && named.length + !!to > 1 || !to && named.length) { text = (to ? `@${handle(to)} ` : '') + text; to = null; if (!this.child) {
      const which = named.filter((p) => !p.member && p.model).map((p) => `@${p.as} = ${p.agent} ${p.model}`).join(t('，', ', ')), models = which ? t(`（${which}）`, ` (${which})`) : '';
      text = (this.x.team?.length ? t(`请按 @ 写明的分工安排${models}：`, `Hand this out as the @ says${models}: `) : t(`请按 @ 写明的分工，把各部分委托给它们${models}：`, `Delegate the parts to those named with @${models}: `)) + '\n' + text;
    } }
    if (!to && this.x?.status.state === 'blocked') return toast(t('先处理上面的提示，写好的话会留在这里', 'Answer the question above first. Your text stays here'), true);
    const all = this.toAll && this.others().length && !to ? [this, ...this.others()] : [this];
    const ok = await act(null, () => (to ? this.pass(to, text) : Promise.all(all.map((talk) => talk.say(text)))));
    if (ok) { this.box.value = ''; this.box.address(null); this.follow.back(); render(); }
  }
  // people are those whom a message can go to from here: the members of the
  // team, and other agents.
  people(word) {
    const x = this.x, lead = topOf(x), team = [{ y: lead }, ...crewOf(lead)].map(({ y }) => y).filter((y) => y !== x);
    const members = crewed(task_()) ? team.map((y) => ({ member: y.id, agent: y.agent, label: roleName(y), hint: atWork(y).text })) : [];
    if (this.child) return members;
    const others = usable().filter((a) => READABLE.includes(a.id) && (x.team?.length ? x.team.some((m) => m.agent === a.id) : true));
    return [...members, ...byModel(others, word === '*' ? '*' : word, x.team?.length ? t('让负责人交给它', 'The lead hands it on') : t('由它回答', 'It answers')).filter((p) => x.team?.length || p.agent !== x.agent || p.model !== (x.model || ''))];
  }
  async pass(to, text) {
    if (to.member) {
      const y = state.terminals.find((z) => z.id === to.member);
      if (!y) throw new Error(t('它已经不在了。', 'It is gone.'));
      const talk = y.parent ? talkOf(helperOf(y)) : talks.get(y.workspaceId);
      await talk.say(text);
      if (y.parent) openHelper(y.id);
      return true;
    }
    if (this.x.team?.length) { const who = to.model ? `${to.label} (${to.agent} ${to.model})` : to.label; return this.say(t(`请把这件事交给 ${who}：`, `Hand this to ${who}: `) + text); }
    this.picked = { agent: to.agent, model: to.model || (to.agent === this.x.agent && this.x.model) || '', plan: false };
    return this.say(text);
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
    const x = this.x, busy = look(x) === 'working', after = this.turns?.length || 0;
    if (this.child) {
      await api('POST', `/terminals/${this.child}/say`, { text });
      if (!busy) this.sent = { text, after }; // otherwise the record of the team shows it
    } else {
      const c = this.choice, queued = busy && (this.changes(c) || isOrder(text));
      // Another agent gets it with all that was said before, where a command would be nothing but a word.
      if (c.agent !== x.agent && isOrder(text)) { const [, name, rest] = text.match(/^\/(\S+)\s*([\s\S]*)$/), own = ownOrders(c.agent).find((p) => p.name === name); if (own) text = rest && rest !== own.usual ? own.words + '\n' + rest : own.words; }
      await api('POST', `/workspaces/${this.ws}/chat`, { text, ...c });
      this.picked = null;
      view.sel = null; // something new begins, so the page follows it
      if (!queued) this.sent = { text, after, mid: busy };
    }
    this.follow.back();
    setTimeout(() => this.load(), 400);
  }
  others() { return members().filter((m) => m.ws !== this.ws).map((m) => talks.get(m.key)).filter(Boolean); }

  // track loads the conversation again when something has happened to it.
  track(x) {
    const s = x ? look(x) : 'stopped';
    const news = JSON.stringify([x?.id, s, x?.answer, placesOf(wsOf(this.ws)).map((w) => [w.id, w.accepted, w.applied?.length]), x?.halted, x?.queued, x?.log?.length, x?.failed, x?.compacting, wsOf(this.ws)?.back]);
    if (news === this.news) return;
    this.news = news;
    this.since = Date.now();
    this.load();
    // Files and transcripts can land a moment after the state changes.
    if (s !== 'working') { setTimeout(() => this.load(), 1300); setTimeout(render, 4200); }
  }

  // settle has what is to be decided about the whole work: at the end of the
  // conversation, and above it if several stand side by side.
  settle(x, many) {
    const w = wsOf(this.ws), all = placesOf(w), s = x ? look(x) : 'stopped', done = all.filter((p) => p.applied?.length), applied = all.some((p) => p.accepted) && !this.files.length && s !== 'working';
    const files = this.files.some((f) => !repoOf(wsOf(f.ws))?.scratch) && s !== 'working' && !w.main && !this.child && !w.parent;
    const where = done.length > 1 ? t(` ${done.length} 个仓库`, `${done.length} repositories`) : t(`${/^\w/.test(goal(done[0] || w)) ? ' ' : ''}${goal(done[0] || w)}`, goal(done[0] || w));
    return [
      all.length < 2 && (files || applied && w.check) ? this.checkState(w, s) : '',
      applied ? [h('span', { className: 'dim' }, t(`已采用到${where}`, `Applied to ${where}`)), done.length ? h('button', { type: 'button', className: 'undo1', title: t('把这次采用的改动从项目里拿出来，这个对话里的文件还在', 'Takes the applied changes out of the project. The files of this conversation stay'), onclick: () => undoDialog(w) }, t('撤销', 'Undo')) : '']
        : files ? h('button', { type: 'button', className: 'btn applyb' + (many ? '' : ' p'), title: t('把这些文件写进原来的文件夹', 'Writes these files into the original folder'), onclick: (e) => accept(w, e.currentTarget, this) }, t('采用', 'Apply')) : ''];
  }
  // bits are for the bar above one of several conversations.
  bits(m, many) {
    const x = m.x, s = x ? look(x) : 'stopped';
    return [
      s === 'blocked' || s === 'error' ? h('span', { className: s === 'error' ? 'red' : 'amb' }, stateText(x)) : '',
      this.settle(x, many),
      !this.child && (many || view.solo) ? button(view.solo ? 'small' : 'big', view.solo ? t('恢复并排', 'Side by side') : t('只看这个', 'Only this one'), () => { view.solo = view.solo ? null : m.key; render(); }) : ''];
  }
  // checkState tells what came out when Tengen itself has checked the result.
  checkState(w, s) {
    if (state.checking?.includes(w.id)) return h('span', { className: 'chk dim' }, mark('working'), t('正在检查', 'Checking'));
    const c = w.check, last = this.turns?.at(-1)?.start;
    if (!c || s === 'working' || ms(c.at) < ms(last)) return '';
    return h('button', { type: 'button', className: 'chk ' + (c.ok ? 'ok' : 'bad'), title: c.command, onclick: () => checkDialog(w, c, this) }, icon(c.ok ? 'done' : 'error'), c.ok ? t('检查通过', 'Check passed') : t('检查没通过', 'Check failed'));
  }
  // since is when the present or the latest work began.
  get begun() { const x = this.x, last = this.turns?.at(-1)?.start; return ms(began(x)) > ms(last) ? began(x) : last; }

  // update draws the conversation. alone means that it has no bar of its own.
  // face shows one side only. crew is set for the members of a team; beside is
  // then what the panel of its lead shows.
  update(m, { alone, face, crew, beside }) {
    const w = wsOf(this.ws), x = this.x = m.x;
    const s = !x ? 'stopped' : x.judge === 'lead' ? 'blocked' : look(x), planning = x?.status.kind === 'plan', many = !!face;
    this.track(x);
    if (x?.unread && document.hasFocus()) markSeen(x.id);
    const readable = x && READABLE.includes(x.agent);
    if (beside == null && this.panel.parentNode !== this.split) this.split.append(this.panel); // it was led by this one for a while
    // Side by side there is room for one view each; a single one has a panel.
    const open = !many && panelOn() ? view.panel || 'diff' : '';
    const chat = readable && (many ? face === 'chat' : !(open && (view.wide || narrow())));
    const panel = beside ?? (many ? (face === 'chat' ? (readable ? '' : 'cli') : face) : open || (readable ? '' : 'cli'));
    this.chat.hidden = !chat;
    this.panel.hidden = !panel;
    this.host.hidden = panel !== 'cli';
    this.preview.el.hidden = panel !== 'prev';
    this.diff.el.hidden = panel !== 'diff';
    this.many = many && !crew;
    this.head.hidden = !!alone || beside != null;
    this.head.className = 'ph' + (crew ? ' mh' : '');
    if (crew && beside == null) this.crewHead(x, face);
    else if (!this.head.hidden) paint(this.head, x ? mark(s, stateText(x), x.agent) : '', x ? agentIcon(x.agent) : '', h('b', { className: 'el' }, m.label), h('span', { className: 'dim el g1' }, x ? [modelLabel(x.agent, x.model) || '', s === 'working' ? [' ', timer(this.begun)] : ''] : ''), this.bits(m, true));
    if (panel) this.drawPanel(w, x, panel, many, readable, crew);
    if (chat) this.drawChat(w, x, s, planning, panel === 'cli', crew);
  }

  crewHead(x, face) {
    const used = tokensOf(this.turns || []);
    const tab = (id, ...label) => h('button', { type: 'button', role: 'tab', 'aria-selected': String(face === id), onclick: () => { view.inner = id; render(); } }, label);
    const kept = view.sel === x.id && button('pin', t('一直显示这个帮手。点一下，恢复自动切换到正在工作的', 'Stays on this helper. Press to follow whoever works again'), () => { Object.assign(view, { sel: null, inner: 'chat' }); render(); });
    if (kept) { kept.classList.add('auto1'); kept.append(t('回到自动', 'Follow')); }
    paint(this.head, h('b', { className: 'el' }, roleName(x)), h('span', { className: 'dim el md1', title: x.why || '' }, [agentName(x.agent) + (x.model || x.why ? ' · ' + modelOf(x) : ''), spent(used)].filter(Boolean).join(' · ')), h('span', { className: 'g1' }), kept || '',
      h('div', { className: 'seg', role: 'tablist' }, tab('chat', t('对话', 'Chat')), tab('cli', t('命令行', 'CLI'))),
      button('chev', view.fold ? t('展开流程', 'Show everybody') : t('收起流程，只留这一行', 'Show this one only'), () => { view.fold = !view.fold; render(); }, { className: 'ib foldb' + (view.fold ? ' down' : '') }));
  }

  drawPanel(w, x, panel, many, readable, crew) {
    // An agent that handed over has ended; what it said is in the conversation.
    const list = this.child ? [x] : termsOf(w.id).filter((y) => y === x || y.agent === 'shell');
    const at = list.find((y) => y.id === this.tab) || x || list[0];
    this.cliShown = panel === 'cli' && at?.id;
    const pick = (id, term) => { if (term) this.tab = term; if (many && !crew) { view.face = id; render(); } else setPanel(id); if (term) panes.get(term)?.focus(); };
    const slim = !many && narrow(), repo = repoOf(w);
    this.strip.hidden = !!this.child || crew && panel !== 'cli';
    const tab = (on, onclick, label, close) => h('span', { className: 'tab' + (on ? ' on' : '') }, h('button', { type: 'button', className: 'f', role: 'tab', 'aria-selected': String(on), onclick }, label), close || '');
    paint(this.strip, slim && readable ? toChat() : '', many ? '' : tab(panel === 'diff', () => pick('diff'), [repo?.scratch || repo?.folder ? t('文件', 'Files') : t('仓库', 'Files'), this.files.length ? h('span', { className: 'dim' }, this.files.length) : '']),
    list.map((y) => tab(panel === 'cli' && y === at, () => pick('cli', y.id), [agentIcon(y.agent), agentName(y.agent)],
      y.agent === 'shell' ? button('x', t('关闭终端', 'Close terminal'), (e) => act(e.currentTarget, () => api('DELETE', `/terminals/${y.id}`)), { 'data-id': y.id }) : '')),
    many || panel !== 'prev' && !this.pages(x) ? '' : tab(panel === 'prev', () => pick('prev'), t('浏览器', 'Browser')),
    this.child ? '' : button('plus', t('再开一个命令行', 'Open another command line'), (e) => act(e.currentTarget, async () => pick('cli', (await api('POST', `/workspaces/${w.id}/terminals`, { agent: 'shell' })).id))),
    h('span', { className: 'g1' }),
    many || slim || !readable ? '' : [button(view.wide ? 'small' : 'big', view.wide ? t('同时显示对话', 'Show the conversation too') : t('只看这一边', 'Only this side'), () => { view.wide = !view.wide; render(); }), button('x', t('收起', 'Close the panel'), () => setPanel(''))]);
    if (this.cliShown) places.set(at.id, this.host);
    if (panel === 'prev') this.preview.show(this.filesIn(this.preview.ws), this.said(x));
    if (panel === 'diff') this.diff.update(this.files);
  }
  filesIn(ws) { const list = this.files.filter((f) => f.ws === ws); list.stamp = this.files.stamp; return list; }
  said(x) { return this.child || !x ? this.turns : [...(this.turns || []), ...crewOf(x).flatMap(({ y }) => talks.get(y.id)?.turns || [])]; }
  // pages tells whether there is something for the browser.
  pages(x) { return this.preview.visited.length > 0 || this.files.some((f) => f.status !== 'deleted' && /\.html?$/i.test(f.path)) || addresses(this.said(x)).length > 0; }

  drawChat(w, x, s, planning, beside, crew) {
    const last = this.turns?.at(-1);
    if (this.sent?.mid && s !== 'working' && Date.now() - this.since > 12000) this.sent = null;
    const answered = !!last?.answer && !this.sent;
    // Without an answer the terminal shows why: a sign-in, a question or an error.
    const lost = !this.sent && !x.fresh && !x.halted && !last?.failed && this.turns != null && !answered && ['done', 'idle', 'error', 'stopped'].includes(s) && Date.now() - this.since > 4000;
    const menu = s === 'blocked' && !planning && x.menu; // it can be answered with buttons
    let term = (s === 'blocked' && !planning || lost) && !menu;
    // A menu can be read a moment after the agent has stopped. Until then the
    // command line would only flash up.
    if (!term) this.bare = 0;
    else if (!this.bare) { this.bare = Date.now(); setTimeout(render, 800); }
    if (term && Date.now() - this.bare < 750) term = false;
    // The terminal next to the conversation is not shown a second time.
    const there = beside && this.cliShown === x.id;
    if (term && !there) places.set(x.id, this.slot);
    this.slot.hidden = !term || there;

    const turns = [...(this.turns || [])], fresh = this.sent && !this.sent.mid;
    if (fresh) turns.push({ ask: this.sent.text, agent: x.agent, terminal: x.id, start: new Date(this.sent.at ||= Date.now()).toISOString() });
    const events = turns.map(() => []), all = this.events(x, turns);
    for (const e of all) events[turnAt(turns, e.at)]?.push(e);
    const n = turns.length - 1, planAt = x.plan && x.planState === 'approved' ? turnAt(turns, x.planAt || x.log?.[0]?.at || turns[0]?.start) : -1;
    const briefAt = x.brief ? turnAt(turns, x.briefAt) : -1;
    const parent = this.child && state.terminals.find((z) => z.id === x.parent), boss = parent && { agent: parent.agent, parent: parent.parent, name: parent.name }, asked = this.child ? this.told(x).filter((e) => e.kind === 'you-more' || e.kind === 'you') : [];
    // What helpers used belongs to the request for which they worked.
    const helped = this.child ? [] : crewOf(x).flatMap(({ y }) => talks.get(y.id)?.turns || []);
    const beside1 = [...(x.asides || []).filter((a) => !a.closed), ...(x.asking ? [x.asking] : [])], entries = turns.flatMap((y, i) => {
      const end = i === n, asides = beside1.filter((a) => turnAt(turns, a.at) === i).map((a) => ['a' + a.at, JSON.stringify([a, a === x.asking, lang]), () => asideCard(a, x)]), live = end && (fresh || s === 'working' || s === 'blocked');
      const o = { end, live, fresh: end && fresh, halted: end && !!x.halted, busy: end && !this.child && crewOf(x).some(({ y: z }) => ['working', 'blocked'].includes(look(z))), events: events[i], plan: i === planAt && x.plan, brief: i === briefAt && [x.brief, x.doneWhen], recalled: !i && !this.child && termsOf(this.ws).find((z) => z.recalled)?.recalled, pending: live && this.sent?.mid && this.sent.text, tokens: tokensOf([y, ...helped.filter((z) => turnAt(turns, z.start) === i)]), byLead: boss && !(i && asked.some((e) => sameText(y.ask, e.text))) && !(end && fresh) && boss };
      return [['t' + i, JSON.stringify([y, o, live && [s, x.status, x.question, atWork(x), x.compacting], lang]), (node) => (node?.round || new Round(this)).draw(y, i, o)], ...asides];
    });
    // What the user went back behind, where it was.
    const back = (!this.child || w.parent) && w.rewound, redone = back && back.again, undoing = this.child ? redoCard : backCard;
    if (back) entries.splice(entries.findLastIndex(([k]) => k === 't' + (turns.filter((y) => ms(y.start) < ms(back.at)).length - 1) || /^a/.test(k) && ms(k.slice(1)) < ms(back.at)) + 1, 0, ['back', back.at + back.turns + lang, () => h('p', { className: 'dim bk1' }, h('span', {}, redone ? t('已重做', 'Done again') : this.child ? t('已换回之前的成果', 'The earlier result is back') : back.team ? t('整个团队已退回，之后的成果收起来了', 'The whole team went back, and what came after is put away') : back.turns ? t(`已退回，收起了 ${back.turns} 轮`, `Went back, ${back.turns} ${back.turns > 1 ? 'rounds' : 'round'} put away`) : t('已恢复，中间的改动收起来了', 'Brought back, the changes in between are put away')), h('button', { type: 'button', onclick: (e) => undoing(this, null, e.currentTarget) }, this.child && !redone ? t('换回来', 'Switch back') : t('恢复', 'Undo')))]);
    const place = there ? t('右边', 'on the right') : t('下面', 'below');
    const say = (key, text, cls = 'dim') => entries.push([key, text, () => h('p', { className: cls }, text)]);
    if (this.turns && !turns.length && !back && s !== 'blocked') say('none', t('还没有对话。', 'Nothing said yet.'));
    if (x.planning && !this.child && !this.sent && turns.at(-1)?.answer && ['done', 'idle', 'stopped'].includes(s)) entries.push(['ready', lang, () => h('div', { className: 'ready' }, icon('plan'),
      h('span', { className: 'g1' }, h('b', {}, t('这是计划，还没有开始做。', 'This is the plan. Work has not started.')), ' ', h('span', { className: 'dim' }, t('想调整，直接在下面说。', 'To adjust it, just say so below.'))),
      h('button', { type: 'button', className: 'btn p', onclick: (e) => act(e.currentTarget, () => this.approve()) }, t('同意，开始做', 'Approve and start')))]);
    // What came out, and what is to be done with it, is one card.
    const homes = this.child || w.parent ? [w] : placesOf(w), still = s !== 'working' && s !== 'blocked';
    const over = this.child || w.parent || this.many ? '' : JSON.stringify(homes.map((p) => [p.id, p.accepted, p.applied?.length, p.check, state.checking?.includes(p.id)]).concat(this.turns?.at(-1)?.start)) + lang;
    const seeAll = () => h('button', { type: 'button', className: 'link1', onclick: () => { this.diff.open(''); this.many ? (view.face = 'diff', render()) : setPanel('diff'); } }, t('看改动', 'See changes'));
    if (this.files.length && still && !this.child) entries.push(['files', this.files.stamp + over + lang, () => fileList(this.files, (f) => this.see(f.path, f.ws), this, homes.length > 1 && !this.many ? this.rows(homes, s) : '', this.many ? '' : [this.settle(x).slice(0, 1), seeAll(), this.settle(x).slice(1)])]);
    else if (over && homes.some((p) => p.accepted) && still && !this.files.length) entries.push(['files', over, () => h('div', { className: 'fl' }, h('header', {}, h('div', { className: 'sum2' }, mark('done'), this.settle(x)[1][0]), h('span', { className: 'g1' }), this.settle(x)[0], this.settle(x)[1][1]))]);
    // What of it is not on GitHub yet.
    const up = this.child || !still ? [] : homes.map((p) => ({ w: p, r: repoOf(p), s: syncOf(repoOf(p)) })).filter(({ w: p, s: y }) => y?.name && y.up && y.of?.includes(p.id) && notNow(p.repoId) !== y.head);
    for (const { r } of up) lookAt(r);
    // A card at work stays until all is there, or something new comes.
    const since = JSON.stringify([homes.map((p) => [p.id, p.applied?.length, p.undone]), turns.length]);
    if (this.up?.el.begun && this.up.since === since) entries.push(['upload', 'same', () => this.up.el]);
    else if (up.length) entries.push(['upload', JSON.stringify(up.map(({ w: p, s: y }) => [p.id, y.head, y.up, y.down, y.aside, y.branch, y.to, y.buried, y.of, p.undone, p.check?.ok])) + lang, () => (up.length > 1 ? (this.up = { since, el: uploadAll(up) }).el : up[0].s.aside ? asideLine(up[0].s) : uploadCard(up[0].r, up[0].w))]);
    if (planning) entries.push(['plan', x.proposal?.at + lang, () => this.decide(x)]);
    else if (s === 'blocked' && !menu) say('stuck', x.status.msg || (x.status.kind === 'setup' ? t('它在等你登录或确认，在' + place + '操作即可。登录只需要一次。', `It waits for a sign-in or a confirmation. Answer it ${place}. You sign in only once.`) : t('它在等你回答，在' + place + '操作即可。', `It waits for your answer ${place}.`)), 'amb');
    else if (lost) say('lost', s === 'stopped' ? t('它已停止，还没有给出结果。', 'It has stopped without a result.') : t('没有读到回答，请看' + place + '的命令行。', `No answer was found. See its command line ${place}.`));
    entries.push(['slot', '', () => this.slot]);
    this.scroll.setAttribute('aria-label', t('对话', 'Conversation'));
    keep(this.thread, entries);
    if (!this.drawn && this.turns != null) { this.drawn = true; this.follow.jump(); }

    // The box below. A question that waits takes its place.
    // The conversation of the lead next to this one asks it already.
    const atLead = this.child && menu && [...(talks.get(topOf(x)?.workspaceId)?.calls.children || [])].some((el) => el.matches('.ask') && el.dataset.id === x.id && el.getClientRects().length);
    const card = menu && !atLead ? this.card = this.card?.key === x.id + menu.id + menu.cut + x.judge + lang ? this.card : { key: x.id + menu.id + menu.cut + x.judge + lang, el: askCard(x) } : this.card = null;
    const typed = this.box.el.contains(document.activeElement);
    keep(this.asks, card ? [[card.key + (card.n ||= ++drawnCards), '', () => card.el]] : []);
    this.foot.hidden = !!w.parent && !this.child;
    // Who is writing goes on doing so. What is written cannot be sent before the
    // question is answered, and must not go anywhere else.
    const busy = card && typed && (this.box.value || Date.now() - (this.box.touched || 0) < 1500);
    setFold(this.write, !card || busy);
    // Whoever is writing must not answer it by accident.
    if (card && !card.shown) { card.shown = true; if (typed && !busy) card.el.focus({ preventScroll: true }); }
    if (this.foot.hidden) return;
    this.drawCalls(x, crew);
    const working = s === 'working', name = roleName(x), lead = topOf(x), team = !!lead.team?.length;
    const stuck = s === 'blocked' && !menu || !this.child && !this.turns?.length && !x.running && !x.fresh;
    this.box.text.disabled = stuck && !typed;
    const later = x.agent === 'antigravity' ? t('它做完手上的事就会看到', 'it reads this when its current work is done') : t('它做完这一步就会看到', 'it reads this after its current step');
    this.box.ghost.place(s === 'blocked' ? (planning ? t('先确认上面的分工', 'Decide on the plan above first') : atLead ? t('在负责人的会话里决定', 'Decide in the conversation of the lead') : there && !menu ? t('先回答右边的提示', 'Answer on the right first') : t('先处理上面的提示', 'Deal with the message above first'))
      : x.question ? t('替负责人回答它', 'Answer it in place of the lead') : crew && working ? t(`对${gap(name)}说，${later}`, `Tell ${name}, ${later}`) : this.child ? t(`直接对${gap(name)}说，${team ? '负责人也会知道' : '让它接着做'}`, `Tell ${name}${team ? ', the lead gets to know it' : ' what to do next'}`) : t('接着说，Shift + Enter 换行', 'Go on. Shift + Enter for a new line'));
    this.box.text.setAttribute('aria-label', this.child ? t(`对${gap(name)}说`, `Message to ${name}`) : t('消息', 'Message'));
    this.box.ghost.offer(s === 'done' && !this.sent ? x.next || '' : '');
    // Whoever stops a lead means all of its team.
    const crewBusy = !this.child && team && crewOf(x).some(({ y }) => look(y) === 'working'), stopWord = crewBusy ? t('停下整个团队', 'Stop the whole team') : t('停止', 'Stop');
    const stop = working || crewBusy ? h('button', { type: 'button', className: 'go', title: stopWord, 'aria-label': stopWord, onclick: (e) => act(e.currentTarget, () => api('POST', crewBusy ? `/tasks/${taskIdOf(w)}/stop` : `/terminals/${x.id}/interrupt`)) }, icon('stop')) : '';
    const go = h('button', { className: 'go p', disabled: stuck, title: t('发送', 'Send'), 'aria-label': t('发送', 'Send') }, icon('send'));
    if (this.child) return this.box.tools('', [gauge(x), stop, go]);
    const c = this.choice, leads = x.team?.length;
    this.box.tools(
      members().length > 1 ? h('label', { className: 'check' }, h('input', { type: 'checkbox', checked: !!this.toAll, onchange: (e) => { this.toAll = e.target.checked; } }), t('发给全部', 'To everyone')) : '',
      [leads || !canPlan(c.agent) ? '' : h('button', { type: 'button', className: 'pill plan', 'aria-pressed': String(!!c.plan), title: t('只做计划，不改文件，等你同意', 'Only plan and change nothing until you approve'), onclick: () => { this.picked = { ...c, plan: !c.plan }; render(); this.box.focus(); } }, icon('plan'), t('计划', 'Plan')),
        pill(modelName(c.agent, c.model), (e) => pickModel(e.currentTarget, c, [...usable().filter((a) => a.id === x.agent), ...usable().filter((a) => a.id !== x.agent && READABLE.includes(a.id))], (agent, model) => { this.picked = { agent, model, plan: c.plan && canPlan(agent) }; render(); this.box.focus(); }), t('选择下一条消息用的型号', 'Model for the next message')), gauge(x), stop, go]);
    const q = x.queued, other = c.agent !== x.agent;
    paint(this.queue, q ? h('div', { className: 'card' }, h('span', { className: 'g1' }, h('span', { className: q.error ? 'red' : 'dim' }, q.error || t(`做完后发给 ${modelName(q.agent, q.model)}：`, `Goes to ${modelName(q.agent, q.model)} afterwards: `)), ' ', q.text),
      q.error ? h('button', { type: 'button', className: 'btn', onclick: (e) => act(e.currentTarget, () => api('POST', `/workspaces/${w.id}/chat`, { text: q.text, agent: q.agent, model: q.model, plan: q.plan }).then(() => api('DELETE', `/workspaces/${w.id}/queue`))) }, t('重试', 'Retry')) : '',
      button('x', t('取消这条', 'Take it back'), (e) => act(e.currentTarget, () => api('DELETE', `/workspaces/${w.id}/queue`)))) : '',
    this.picked && this.changes(c) ? h('p', { className: 'dim' }, [
      working ? t('它做完手上的事后，新的选择才生效。', 'Your new choice applies once the current work is done.') : other && leads ? t(`下一条起由 ${agentName(c.agent)} 当负责人。它会接手对话、简报和帮手，正在工作的帮手不受影响。`, `From the next message on ${agentName(c.agent)} leads. It takes over the conversation, the brief and the helpers; those at work go on.`) : other ? t(`下一条起由 ${agentName(c.agent)} 接着做，它会看到之前的对话和文件。`, `${agentName(c.agent)} takes over from the next message, with the conversation and files so far.`) : c.model !== (x.model || '') ? t('下一条起使用新选的型号。', 'The new model is used from the next message on.') : '',
      !!c.plan === !!x.planning ? '' : c.plan ? t('下一条起先只做计划，不改文件。', 'From the next message on it only plans and changes nothing.') : t('下一条起可以动手改文件。', 'From the next message on it may change files.')].filter(Boolean).join(' ')) : '');
  }

  // drawCalls shows above the box of a lead which helpers wait for the user.
  drawCalls(x, crew) {
    const need = this.child || !crew ? [] : crewOf(x).map(({ y }) => y).filter((y) => look(y) === 'blocked');
    // The first is asked here in full, as if one had opened that helper.
    keep(this.calls, need.map((y, i) => [y.id + (y.menu?.id || '') + !i, JSON.stringify([y.menu, y.status, y.judge, y.name, lang]), () => {
      if (y.menu && !i) return askCard(y);
      const about = y.menu && readMenu(y.menu, y.status.msg)?.about || saidBy(y);
      return h('div', { className: 'note2' }, mark('blocked'), h('b', { className: 'el' }, roleName(y)), h('span', { className: 'el g1' }, stateText(y), ' ', h('span', { className: 'dim' }, about)),
        h('button', { type: 'button', className: 'btn', 'data-id': y.id, onclick: () => openHelper(y.id) }, t('打开', 'Open')));
    }]));
  }

  // rows says for each of several repositories what is different and whether it works.
  rows(all, s) {
    return all.map((p) => {
      const mine = this.files.filter((f) => f.ws === p.id);
      return !mine.length ? '' : h('div', { className: 'rr1' }, repoIcon(repoOf(p)), h('b', { className: 'el' }, placeOf(repoOf(p)) || t('这个对话', 'This conversation')), h('span', { className: 'dim' }, t(`${mine.length} 个文件`, `${mine.length} file${mine.length > 1 ? 's' : ''}`)), h('span', { className: 'g1' }), this.checkState(p, s));
    });
  }
  // see shows a file: in the browser if it is a page, or else among the files.
  see(path, ws = this.ws) {
    if (RESULTS.test(path)) { this.preview.at(ws); this.preview.open(path); return showFile(); }
    this.diff.open(path, ws);
    if (this.many) { view.face = 'diff'; render(); } else setPanel('diff');
  }

  // told is what the record of the lead says about this helper.
  told(x) { return (state.terminals.find((y) => y.id === x.parent)?.log || []).filter((e) => e.helper === x.id); }

  // events is what happened between the agents and with the user, as seen from x.
  events(x, turns) {
    const own = (x.log || []).map((e) => ({ ...e, event: true }));
    if (!this.child) return own;
    // What was read is in the transcript, as a request or in the middle of one.
    const read = (e) => turns.some((y) => sameText(y.ask, e.text) || y.steps?.some((p) => p.kind === 'you' && sameText(p.text, e.text)));
    return [...this.told(x).filter((e) => ['ask', 'reply', 'you-reply', 'merge', 'stop', 'compact', 'compact-failed'].includes(e.kind) || ['you', 'more', 'tell'].includes(e.kind) && !read(e)).map((e) => ({ ...e, event: true, mine: true })), ...own];
  }

  // decide shows who is to do what. Each part has one control, which says who does
  // it: another agent, the helper of another part, the lead, or nobody.
  decide(x) {
    const p = x.proposal, more = !!x.parts?.length, lead = agentName(x.agent), parts = p.parts.map((q) => ({ ...q, by: '' }));
    const body = h('div', { className: 'share' }), count = h('span', { className: 'dim' }), list = h('ol', {});
    const note = h('textarea', { rows: 1, oninput: () => draw() });
    note.placeholder = more ? t('想说明一下就写在这里', 'Anything to say about it') : t('还想调整什么，写在这里', 'Anything else to change');
    note.setAttribute('aria-label', t('对分工的意见', 'Your remarks on the plan'));
    const answer = (approve) => (e) => act(e.currentTarget, () => api('POST', `/terminals/${x.id}/plan`, { approve, note: note.value, parts, at: p.at }));
    const yes = h('button', { type: 'button', className: 'btn p', onclick: answer(true) }), no = h('button', { type: 'button', className: 'btn', onclick: answer(false) }, more ? t('不用加', 'Do without') : t('让它重新分', 'Have it plan again'));
    const own = (i) => !parts[i].by;
    const set = (i, by, to) => {
      // Who was with this one goes where it goes, or has a helper of its own again.
      if (by) parts.forEach((q, k) => { if (q.by === String(i + 1)) q.by = k + 1 === +by ? '' : by === 'nobody' ? '' : by; });
      Object.assign(parts[i], to, { by });
      draw();
      list.querySelector(`[data-part="${i}"]`)?.focus();
    };
    const choose = (i, el) => {
      const q = parts[i], team = [...new Set(x.team.map((m) => m.agent))].map((id) => state.agents.find((a) => a.id === id)).filter(Boolean);
      menuOf(el, [
        ['', own(i) ? t('换人或换型号…', 'Another agent or model…') : t('单独派一个帮手…', 'A helper of its own…'), () => pickModel(list.querySelector(`[data-part="${i}"]`), q, team, (agent, model) => set(i, '', { agent, model }))],
        ...parts.map((o, k) => k !== i && own(k) && q.by !== String(k + 1) && ['', t(`和“${o.name}”交给同一个人`, `Same helper as “${o.name}”`), () => set(i, String(k + 1))]),
        q.by !== 'lead' && ['', t(`负责人自己做`, 'The lead does it'), () => set(i, 'lead')],
        q.by !== 'nobody' && ['', t('不做这部分', 'Leave it out'), () => set(i, 'nobody'), 'red'],
      ]);
    };
    const row = (q, i) => {
      const with1 = +q.by > 0, off = q.by === 'nobody', who = q.by === 'lead' ? x.agent : q.agent;
      const said = with1 ? t('同一个人', 'Same helper') : q.by === 'lead' ? t('负责人', 'Lead') : off ? t('不做', 'Left out') : [agentName(q.agent), q.model ? modelLabel(q.agent, q.model) : usualModel(q.agent)].filter(Boolean).join(' · ');
      return h('li', { className: with1 ? 'with1' : off ? 'off' : '' }, h('span', { className: 'gi' }, with1 || off ? '' : agentIcon(who)),
        h('div', {}, h('b', {}, q.name, q.repo ? h('span', { className: 'dim in2' }, t(`在 ${q.repo}`, `in ${q.repo}`)) : ''), h('p', {}, q.what, q.by ? '' : h('span', { className: 'dim' }, q.why))),
        h('button', { type: 'button', className: 'pill', 'data-part': i, 'aria-label': t(`“${q.name}”由谁做：${said}`, `Who does “${q.name}”: ${said}`), title: with1 || q.by || q.model ? '' : modelName(q.agent, ''), onclick: (e) => choose(i, e.currentTarget) }, h('span', { className: 'el' }, said), icon('pick')),
        q.by ? h('span', {}) : button('x', t(`去掉这个帮手，“${q.name}”由负责人做`, `Remove this helper, the lead does “${q.name}”`), () => set(i, 'lead')));
    };
    const draw = () => {
      const n = parts.filter((q) => !q.by).length, moved = parts.some((q, i) => q.by || q.agent !== p.parts[i].agent || (q.model || '') !== (p.parts[i].model || ''));
      count.className = n > 3 ? 'amb' : 'dim'; count.textContent = more ? '' : n > 3 ? t(`${n} 个帮手，偏多。能一起做的，点右边交给同一个人`, `${n} helpers are many. Parts that belong together can go to one of them, on the right`) : n ? t(`${n} 个帮手，负责人是 ${lead}`, `${n} helper${n > 1 ? 's' : ''}, led by ${lead}`) : t(`都由负责人 ${lead} 来做`, `All of it is done by the lead, ${lead}`);
      list.replaceChildren(...parts.flatMap((q, i) => (+q.by > 0 ? [] : [row(q, i), ...parts.map((o, k) => (o.by === String(i + 1) ? row(o, k) : '')).filter(Boolean)])));
      yes.textContent = moved ? t('按这样开始', 'Start like this') : more ? t('同意加人', 'Add') : t('同意，开始', 'Approve and start');
      no.hidden = !more && !note.value.trim();
    };
    body.append(h('header', {}, h('b', {}, more ? t(`想再加 ${parts.length} 个帮手`, `Wants ${parts.length} more helper${parts.length > 1 ? 's' : ''}`) : t('分工', 'Who does what')), count), p.text ? h('div', { className: 'sum1' }, markdown(p.text, h)) : '', list, h('footer', {}, note, h('div', { className: 'ops' }, no, yes)));
    draw();
    return body;
  }
}
let drawnCards = 0;
const topOf = (x) => { for (let y; x?.parent && (y = state.terminals.find((z) => z.id === x.parent));) x = y; return x; };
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

// After a failure an account is left alone for a while.
const rests = (u) => u?.retry && new Date(u.retry) > Date.now();

let accountsBox = null, naming = ''; // the open dialog, and the agent that gets another account
const accountsDialog = () => settings('usage');
let settingsBox = null; // the open dialog
// settings has everything that is not about one conversation, one side at a time.
function settings(at = 'usage') {
  if (settingsBox) return settingsBox.show(at);
  const parts = [['usage', 'gauge', t('额度与账号', 'Usage and accounts')], ['repos', 'github', t('仓库', 'Repositories')], ['board', 'web', t('手机看板', 'Dashboard on the phone')], ['notify', 'bell', t('通知', 'Notifications')], ['data', 'box', t('数据与运行', 'Data')]];
  const nav = h('nav', { role: 'tablist' }), body = h('div', { className: 'setb' }), boxes = {};
  const d = dialog(t('设置', 'Settings'), [h('div', { className: 'sets' }, nav, body)], '', null, 'set1');
  d.querySelector('h2').append(h('span', { className: 'g1' }), button('x', t('关闭', 'Close'), () => d.close()));
  d.addEventListener('close', () => { settingsBox = accountsBox = null; naming = ''; render(); });
  const make = {
    usage: (box) => { api('POST', '/usage').catch(() => {}); box.className = 'acc'; },
    board: (box) => { box.className = 'acc'; boardSettings(d, box); phoneSettings(d, box); },
    notify: notifyPart, data: (box) => dataPart(d, box), repos: (box) => { box.className = 'reps'; },
  };
  settingsBox = {
    close: () => d.close(),
    show(id) {
      at = id;
      if (!boxes[id]) { boxes[id] = h('div', {}); make[id](boxes[id]); }
      paint(nav, parts.map(([id, ic, name]) => h('button', { type: 'button', role: 'tab', className: 'it', 'aria-selected': String(id === at), onclick: () => this.show(id) }, icon(ic), h('span', { className: 'g1' }, name))));
      if (body.firstChild !== boxes[id]) body.replaceChildren(boxes[id]);
      accountsBox = id === 'usage' ? boxes.usage : null; // its terminals belong nowhere else
      if (accountsBox) drawAccounts();
      if (id === 'repos') for (const r of state.repos) lookAt(r);
      this.draw();
    },
    draw() { if (boxes.repos) drawRepos(boxes.repos); },
  };
  settingsBox.show(at);
  render();
}
// whereTo lets the user choose the folder for downloads.
const whereTo = (then) => folderDialog(t('下载到哪里', 'Where downloads go'), (name) => t(`以后下载到“${name}”。`, `Downloads go to “${name}” from now on.`), t('每个仓库在里面有自己的文件夹。已经下载的不会移动。', 'Each repository gets a folder of its own in there. Those that are here already stay where they are.'), t('用这个文件夹', 'Use this folder'), async (dir) => { await api('PUT', '/downloads', { dir }); state = await api('GET', '/state'); render(); then?.(); return true; }, state.downloadTo);
// drawRepos lists the folders and what is up between them and GitHub.
function drawRepos(box) {
  const list = state.repos.filter((r) => !r.scratch).sort((a, b) => !!b.got - !!a.got);
  const add = (at) => pickRepo(at, { here: false, get: (from) => getRepo(from), folder: () => repoDialog(), again: () => at.isConnected && add(at) });
  const does = (label, run) => h('button', { type: 'button', className: 'btn', onclick: run }, label);
  paint(box, h('header', {}, h('p', { className: 'dim g1' }, t('Tengen 能在这些仓库和文件夹里工作。更新和上传都要你点了才做。', 'Tengen can work in these repositories and folders. It updates and uploads only when you say so.')), h('button', { type: 'button', className: 'btn', onclick: (e) => add(e.currentTarget) }, icon('plus'), t('添加', 'Add'))),
    h('div', { className: 'set2' }, h('div', {}, h('span', { className: 'setl' }, 'GitHub'), state.github ? [h('span', { className: 'g1 el' }, t('已连接 ', 'Connected as '), h('b', {}, state.github)), does(t('换账号', 'Change'), () => connectAccount(null, true)), does(t('断开', 'Disconnect'), (e) => act(e.currentTarget, () => api('DELETE', '/github').then(() => { account = { on: false }; accountAt = 0; }), t('已断开。Git 里的登录还在，更新和上传照常能用', 'Disconnected. Git still knows you, so updates and uploads go on working')))]
      : [h('span', { className: 'g1 dim' }, t('没有连接。连接后能从你的仓库里直接选。', 'Not connected. Connect it to choose from your repositories.')), does(t('连接', 'Connect'), () => connectAccount())]),
    h('div', {}, h('span', { className: 'setl' }, t('下载到', 'Downloads')), h('span', { className: 'g1 el mono', title: state.downloadTo }, state.downloadTo), does(t('更改', 'Change'), () => whereTo()))),
    (state.downloads || []).filter((d) => !d.repoId || d.error).map(getLine),
    list.length ? list.map((r) => { const s = syncOf(r), word = s ? syncWord(s) : ''; return h('div', { className: 'rep1', 'data-id': r.id, oncontextmenu: (e) => folderMenu(e, r) }, h('button', { type: 'button', className: 'g1', title: r.path, onclick: () => repoSettings(r) }, repoIcon(r), h('span', { className: 'el g1' }, repoFull(r))), word ? h('button', { type: 'button', className: 'link1', onclick: () => syncDialog(r) }, word) : '', button('more', t(`${r.name} 的更多操作`, `More for ${r.name}`), (e) => folderMenu(e, r))); }) : h('p', { className: 'nil' }, t('还没有。点“添加”，从 GitHub 下载一个，或选电脑上的文件夹。', 'None yet. Click “Add” to download one from GitHub, or to choose a folder.')));
}

function drawAccounts() {
  for (const x of state.accounts || []) if (x.login) places.set(x.login.terminal, loginHost(x.agent));
  // Drawing again would take the cursor out of a terminal or a field.
  const key = JSON.stringify([state.accounts, naming, lang, Math.floor(Date.now() / 60000)]);
  if (accountsBox.key === key) return;
  accountsBox.key = key;
  const typed = accountsBox.querySelector('.name input')?.value, inside = accountsBox.querySelector('.signin')?.contains(document.activeElement);
  const login = (agent, account, out) => (e) => act(e.currentTarget, () => api('POST', `/agents/${agent}/login`, { account, out: !!out }));
  const leave = (x, a) => () => dialog(t('退出登录？', 'Sign out?'), [h('p', {}, a.id ? t(`“${a.name}”之后要重新登录才能用。`, `“${a.name}” has to sign in again before it can be used.`) : t(`你在 Tengen 之外用的 ${x.name} 也会一起退出。`, `This also signs you out of ${x.name} outside of Tengen.`))], t('退出登录', 'Sign out'), (b) => act(b, () => api('POST', `/agents/${x.agent}/login`, { account: a.id, out: true })));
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
        rests(u) ? h('p', { className: 'dim' }, t(`为了不再被限制，${clock(u.retry)} 之后才会再读，在那之前手动更新也不读。`, `To not be limited again, this is not read before ${clock(u.retry)}, not even if you ask for it.`)) : '',
        x.login && x.login.account === a.id ? signInBox(x) : '');
    }),
    naming === x.agent ? h('div', { className: 'one name' }, h('input', { type: 'text', maxLength: 40, placeholder: t('给它起个名字，例如“工作”', 'A name for it, such as “Work”'), 'aria-label': t('账号名称', 'Name of the account'), onkeydown: (e) => { if (e.key === 'Enter') { e.preventDefault(); e.currentTarget.nextSibling.click(); } } }),
      h('button', { type: 'button', className: 'btn p', onclick: async (e) => { const name = e.currentTarget.previousSibling.value; if (await act(e.currentTarget, async () => { const { id } = await api('POST', `/agents/${x.agent}/accounts`, { name }); await api('POST', `/agents/${x.agent}/login`, { account: id }); })) { naming = ''; drawAccounts(); } } }, t('添加并登录', 'Add and sign in'))) : '',
    x.canSwitch ? '' : h('p', { className: 'dim' }, t(`${x.name} 同一时间只能登录一个账号，换账号请先退出再登录。`, `${x.name} has one account at a time. Sign out first to change it.`)))),
  h('p', { className: 'dim' }, t('数字由各家 CLI 提供，打开这里时更新，Claude 最多每分钟一次。切换账号后，已有的对话从下一条消息起用新账号，之前的内容都在。', 'The CLIs provide these numbers, updated when you open this, those of Claude at most once a minute. After a switch, open conversations use the new account from their next message on and keep everything said so far.'), ' ', h('button', { type: 'button', className: 'link1', onclick: () => {
    const all = (state.accounts || []).map((x) => x.accounts.find((a) => a.active)?.usage), late = all.filter(rests).map((u) => u.retry).sort();
    return act(null, () => api('POST', '/usage'), late.length && late.length === all.length ? t(`上次没有读到，${clock(late[0])} 之后再试`, `The last try failed. The next one is after ${clock(late[0])}`) : t('正在更新', 'Updating'));
  } }, t('更新额度', 'Update the usage'))));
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
    button('gear', t('设置：仓库、手机看板、通知、数据', 'Settings: repositories, dashboard, notifications, data'), () => settings('repos')));
}

// ---------- the dashboard on the phone ----------

const LEVELS = () => [
  ['state', t('仅状态', 'State only'), t('在工作、在等你还是做完了，项目名，几个帮手各在做什么，检查和采用的结果。', 'Whether it works, waits for you or is done, the name of the project, what the helpers do, the check, and whether it was applied.')],
  ['summary', t('摘要', 'Summary'), t('再加上：指令的开头、等你批准的命令、AI 的提问和选项、回复的开头、型号、帮手的名字。', 'Also the beginning of your request, commands that wait for your approval, questions with their options, the beginning of the answer, the model, and the names of helpers.')],
  ['full', t('完整', 'Everything'), t('再加上：正在运行的命令、正在改的文件名、出错信息和最近约 20 条对话。', 'Also the commands it runs, the names of files it changes, error messages and about the last 20 messages.')],
];
const boardProblem = (e) => ({
  dns: t('找不到这个地址，检查有没有写错。', 'This address was not found. Check the spelling.'),
  refused: t('那台电脑在这个端口上没有服务：看板没有在运行，或端口不对。', 'Nothing runs at this port: the dashboard is not running, or it has another port.'),
  timeout: t('没有回应，检查网络、地址和防火墙。', 'No response. Check the network, the address and the firewall.'),
  tls: t('安全连接没有建立：检查证书，或地址是不是该用 http://。', 'No secure connection. Check the certificate, or whether the address should begin with http://.'),
  network: t('网络不通', 'The network does not work') + (e.detail ? ': ' + e.detail : ''),
  redirect: t('这个地址会跳转到别处。请填写跳转后的地址，Tengen 不会带着口令跟过去。', 'This address leads to another one. Enter that one: Tengen does not follow with the token.'),
  token: t('口令不对。要填看板的 INGEST_TOKEN，不是查看用的口令。', 'Wrong token. It is the INGEST_TOKEN of the dashboard, not the one for viewing.'),
  path: t('那里有服务，但不是看板，检查地址和端口。', 'Something is there, but not the dashboard. Check the address and the port.'),
  old: t('看板服务器还是旧版本，不认识这个功能。先更新它，见看板的 README“更新服务器”。', 'The server of the dashboard is too old for this. Update it first, see “更新服务器” in its README.'),
  keep: t('配对信息没有写进这台电脑', 'What belongs to the phone could not be kept on this computer') + (e.detail ? ': ' + e.detail : ''),
  other: t('那里有回应，但不是看板，检查地址和端口。', 'Something answers there, but not the dashboard. Check the address and the port.'),
  size: t('看板没有接受内容', 'The dashboard refused the content') + ` (${e.detail})`,
  status: t('看板或它前面的代理出错了', 'The dashboard or a proxy before it has an error') + ` (${e.detail})`,
}[e.code] || e.code);
// Without https, others on the way can read along. On this computer nobody is.
const isPlain = (address) => { try { const u = new URL(address); return u.protocol === 'http:' && !/^(localhost|127\.[\d.]+|\[::1\])$/.test(u.hostname); } catch { return false; } };
const plainNote = () => h('p', { className: 'amb' }, t('这个地址没有加密：口令和内容会明文传输，同一网络里的人可能看到。只在你信任的网络里这样用，或改用 https://。', 'This address is not encrypted: others on the way can read the token and the content. Use it only in a network you trust, or use https://.'));

// phoneSettings pairs the app of the dashboard with this computer. What it shows
// in full is encrypted on the way.
const PHONE_DID = () => ({ allow: t('允许了', 'Allowed'), deny: t('拒绝了', 'Denied'), answer: t('回答了', 'Answered'), agree: t('同意了分工', 'Agreed to the plan'), return: t('退回了分工', 'Sent back the plan'), stop: t('停止了', 'Stopped'), say: t('说了', 'Said'), go: t('同意了计划', 'Agreed to the plan') });
function phoneSettings(d, box) {
  let now = null, quiet = true, drawn = '', timer = 0;
  const top = h('header', {}), info = h('div', { className: 'board' }), part = h('section', { hidden: true, 'aria-label': t('手机 App', 'The app on the phone') }, top, info);
  box.append(part);
  const did = (b, method, path, body) => act(b, async () => { now = await api(method, path, body); draw(); again(); });
  const code = (link) => {
    const el = h('div', { className: 'qr1', role: 'img', 'aria-label': t('配对二维码', 'Code to pair') });
    import('./vendor/qrcode.mjs').then(({ default: make }) => { const q = make(0, 'M'); q.addData(link); q.make(); el.innerHTML = q.createSvgTag({ cellSize: 4, margin: 12, scalable: true }); });
    return el;
  };
  function draw() {
    const v = now, p = v.pair, f = v.phone;
    part.hidden = !v.ready;
    const left = p ? Math.max(0, Math.ceil((new Date(p.until) - Date.now()) / 1000)) : 0;
    const count = info.querySelector('.secs1');
    if (count) count.textContent = left;
    const sig = JSON.stringify([v, lang]);
    if (sig === drawn) return;
    drawn = sig;
    const pair = h('button', { type: 'button', className: 'btn' + (f ? '' : ' p'), onclick: (e) => did(e.currentTarget, 'POST', '/remote/pair') }, f ? t('换一部手机', 'Another phone') : t('配对手机 App', 'Pair the app'));
    top.replaceChildren(icon('phone'), h('b', {}, t('手机 App', 'The app on the phone')), h('span', { className: f && !v.error ? '' : 'dim', role: 'status' }, p ? t('正在配对', 'Pairing') : f ? t('已配对', 'Paired') : t('没有配对', 'Not paired')), h('span', { className: 'g1' }),
      ...(p ? [h('button', { type: 'button', className: 'btn', onclick: (e) => did(e.currentTarget, 'DELETE', '/remote/pair') }, t('取消', 'Cancel'))] : f ? [h('button', { type: 'button', className: 'btn', onclick: (e) => did(e.currentTarget, 'DELETE', '/remote') }, t('移除手机', 'Remove the phone')), pair] : [pair]));
    const bad = v.error && (p || f) ? h('p', { className: 'red' }, boardProblem(v.error)) : '';
    if (p?.link) info.replaceChildren(h('div', { className: 'pair1' }, code(p.link), h('div', {}, h('p', {}, t('用手机的系统相机扫，再在看板 App 里点“配对”。', 'Scan this with the camera of the phone, then press “配对” in the app.')),
      h('p', { className: 'dim' }, t('里面没有看板的口令。只能用一次，', 'It has no token of the dashboard in it. It works once, for '), h('span', { className: 'secs1' }, left), t(' 秒后失效。', ' more seconds.')), bad)));
    else if (p && !p.code) info.replaceChildren(h('p', { className: 'dim' }, t('手机扫到了，正在交换密钥…', 'The phone has scanned it. Agreeing on keys…')), bad);
    else if (p) {
      const level = !boardState?.level || boardState.level !== 'state' ? h('label', { className: 'opt1' }, h('input', { type: 'checkbox', checked: quiet, onchange: (e) => { quiet = e.target.checked; } }), h('span', {}, t('把推送改为“仅状态”', 'From now on send “State only”'), h('span', { className: 'dim' }, t('命令和对话就只走加密通道，看板服务器看不到。看板卡片上不再显示指令、帮手名字和回复，要点“去处理”才看得到。', 'Commands and conversations then only go encrypted, and the server of the dashboard cannot read them. The cards there no longer show requests, names of helpers and answers.')))) : '';
      info.replaceChildren(h('p', {}, t(`“${p.name || '手机'}”上显示的也是这 6 位数字吗？`, `Does “${p.name || 'the phone'}” show these six digits too?`)), h('p', { className: 'code1' }, p.code), level,
        h('div', { className: 'ops' }, h('button', { type: 'button', className: 'btn p', onclick: (e) => did(e.currentTarget, 'POST', '/remote/confirm', { code: p.code, stateOnly: !!level && quiet }) }, t('一样，确认', 'Yes, confirm')), h('button', { type: 'button', className: 'btn', onclick: (e) => did(e.currentTarget, 'DELETE', '/remote/pair') }, t('不一样', 'No'))), bad);
    } else info.replaceChildren(...[
      v.over === 'expired' ? h('p', { className: 'amb' }, t('没有在时间内完成，请重新配对。', 'That took too long. Pair again.')) : '',
      f ? h('p', {}, f.name, h('span', { className: 'dim' }, ' · ', f.watching ? t('正在看', 'looking now') : +new Date(f.seenAt || 0) > 0 ? t(`上次打开 ${clock(f.seenAt)}`, `last opened at ${clock(f.seenAt)}`) : t('还没打开过', 'not opened yet'))) : '',
      f?.moved ? h('p', { className: 'amb' }, t('看板地址换过了，这部手机是通过原来的看板配对的，请重新配对。', 'The dashboard has another address now. This phone was paired through the old one, so pair it again.')) : '',
      f && !f.lock ? h('p', { className: 'amb' }, t('这部手机配对时没有设锁屏，只能看、拒绝和停止。设好锁屏后重新配对，才能批准。', 'This phone had no screen lock when it was paired. It can only look, deny and stop. Set one and pair it again to allow things.')) : '',
      bad,
      f ? h('label', { className: 'opt1' }, h('input', { type: 'checkbox', checked: !f.off, onchange: (e) => did(e.target, 'PUT', '/remote', { off: !e.target.checked }) }), h('span', {}, t('允许手机回应', 'The phone may answer'), h('span', { className: 'dim' }, t('批准一次、拒绝、回答提问、确认分工、发消息和停止。除了拒绝和停止，都要先在手机上验证指纹或锁屏密码；删除文件、改系统设置这类有风险的，仍只能在电脑上允许。关掉后只能看。', 'Allow once, deny, answer questions, decide on plans, send messages, and stop. All but to deny and to stop takes a finger or the code of the screen lock. What can do harm, such as deleting files, can still only be allowed here. Without this it only shows them.')))) : '',
      f?.log?.length ? h('div', { className: 'acts1' }, h('p', { className: 'dim' }, t('最近在手机上做的', 'Done on the phone lately')), f.log.toReversed().map((l) => h('p', {}, h('time', { className: 'dim' }, clock(l.at)), ' ', PHONE_DID()[l.do] || l.do, l.why ? h('span', { className: 'dim' }, t('（没有执行）', ' (not done)')) : '', l.about ? h('span', { className: 'dim el', title: l.about }, ' ' + l.about) : ''))) : '',
      h('p', { className: 'dim' }, t('在看板 App 里看等你处理的完整命令、改动、提问和分工，直接回应，也能看对话、和负责人说话。内容在电脑和手机之间加密，看板服务器看不懂，也造不出你的回应。', 'Shows whole commands, changes, questions and plans that wait for you in the app of the dashboard, and lets you answer them, read conversations and talk to the lead. All of it is encrypted between computer and phone: the server of the dashboard can neither read it nor make up an answer.'))].filter(Boolean));
  }
  const load = async () => { try { now = await api('GET', '/remote'); if (d.open) draw(); } catch { /* as above */ } again(); };
  function again() { clearTimeout(timer); if (d.open) timer = setTimeout(load, now?.pair ? 700 : 3000); }
  load();
  d.addEventListener('close', () => { clearTimeout(timer); if (now?.pair) api('DELETE', '/remote/pair').catch(() => {}); });
}
let boardState = null; // the settings of the dashboard, as they were seen last

// boardSettings is a part of the settings. The fields stay as they
// are while the state above them goes on.
function boardSettings(d, box) {
  let now = null, form = null;
  const top = h('header', {}), info = h('div', { className: 'board' }), under = h('div', {});
  box.append(h('section', { 'aria-label': t('手机看板', 'Dashboard on the phone') }, top, info, under));
  const save = (button, edit) => act(button, async () => {
    now = boardState = await api('PUT', '/push', { on: now.on, server: now.server, device: now.device, level: now.level, collector: now.collector, ...edit });
    form = null; under.replaceChildren(); draw(); setTimeout(load, 700);
  });
  const test = async (button, edit, say) => {
    button.disabled = true;
    say.className = 'dim'; say.textContent = t('正在连接…', 'Connecting…');
    try {
      const r = await api('POST', '/push/test', edit);
      say.className = r.ok ? '' : 'red'; say.textContent = r.ok ? t('连接成功，口令也对。', 'It works, and the token is right.') : boardProblem(r.error);
    } catch (e) { say.className = 'red'; say.textContent = explain(e.message); }
    button.disabled = false;
  };
  const edit = () => {
    const line = (props) => h('input', { type: 'text', autocomplete: 'off', spellcheck: false, onkeydown: (e) => { if (e.key === 'Enter') { e.preventDefault(); ok.click(); } }, oninput: () => check(), ...props });
    const server = line({ value: now.server, placeholder: 'https://', inputMode: 'url' });
    const token = line({ type: 'password', autocomplete: 'new-password', placeholder: now.hasToken ? t('已保存，不改就留空', 'Saved. Leave empty to keep it') : '' });
    const device = line({ value: now.device, maxLength: 60 });
    const levels = LEVELS().map(([id, name, what]) => h('label', { className: 'opt1' }, h('input', { type: 'radio', name: 'level', value: id, checked: now.level === id }), h('span', {}, name, h('span', { className: 'dim' }, what))));
    const both = h('input', { type: 'checkbox', checked: now.collector });
    const plain = h('div', {}), say = h('p', { role: 'status' });
    const values = () => ({ server: server.value, token: token.value, device: device.value, level: under.querySelector('[name=level]:checked').value, collector: both.checked });
    const ok = h('button', { type: 'button', className: 'btn p', onclick: (e) => save(e.currentTarget, { ...values(), on: true }) }, now.on ? t('保存', 'Save') : t('保存并开启', 'Save and turn on'));
    const tryIt = h('button', { type: 'button', className: 'btn', onclick: (e) => test(e.currentTarget, values(), say) }, t('测试连接', 'Test the connection'));
    const check = () => { paint(plain, isPlain(server.value.trim()) ? plainNote() : ''); ok.disabled = tryIt.disabled = !server.value.trim() || !(token.value.trim() || now.hasToken); };
    form = h('div', { className: 'one' },
      field(t('看板地址', 'Address of the dashboard'), server), plain,
      field(t('口令', 'Token'), token, t('看板的 INGEST_TOKEN。只存在这台电脑上，保存后不会再显示。', 'The INGEST_TOKEN of the dashboard. It is kept on this computer and never shown again.')),
      field(t('这台电脑的名字', 'Name of this computer'), device),
      h('label', { className: 'opt1' }, both, h('span', {}, t('看板的采集脚本也在这台电脑上运行', 'The collector of the dashboard runs on this computer too'), h('span', { className: 'dim' }, t('勾选后，Claude 和 Antigravity 的额度、用量由它上报，Tengen 只报 Codex 的；Tengen 里的对话仍由 Tengen 上报。脚本要先更新到最新版，不然同一个对话会有两张卡片。', 'Then it tells the usage of Claude and Antigravity, and Tengen only that of Codex. The conversations here are still told by Tengen. Update the collector first, or each of them shows twice.')))),
      h('div', { className: 'field', role: 'radiogroup', 'aria-label': t('上传什么', 'What is uploaded') }, h('span', {}, t('上传什么', 'What is uploaded')), h('div', {}, levels), h('small', { className: 'dim' }, t('不管选哪个，额度和 token 用量（按型号）都会上传；Tengen 不会附上你的邮箱和项目的完整路径。', 'Whichever you choose, the usage of your plans and tokens by model are uploaded. Tengen never adds your email address or the full path of a project.'))),
      say, h('div', { className: 'ops end' }, h('button', { type: 'button', className: 'btn', onclick: () => { form = null; under.replaceChildren(); draw(); } }, t('取消', 'Cancel')), tryIt, ok));
    under.replaceChildren(form);
    check(); draw();
    server.focus({ preventScroll: true });
    form.scrollIntoView({ block: 'nearest' });
  };
  function draw() {
    const v = now, set = v.server && v.hasToken;
    const look = !v.on ? ['dim', t('没有开启', 'Off')] : v.error ? ['red', t('连接失败', 'Not connected')] : v.okAt ? ['', t('已连接', 'Connected')] : ['dim', t('正在连接…', 'Connecting…')];
    paint(top, icon('web'), h('b', {}, t('手机看板', 'Dashboard on the phone')), h('span', { className: look[0], role: 'status' }, look[1]), h('span', { className: 'g1' }),
      form ? '' : [
        set ? h('button', { type: 'button', className: 'btn', onclick: edit }, t('设置', 'Settings')) : '',
        v.on ? h('button', { type: 'button', className: 'btn', onclick: (e) => save(e.currentTarget, { on: false }) }, t('停止推送', 'Turn off')) : h('button', { type: 'button', className: 'btn', onclick: (e) => (set ? save(e.currentTarget, { on: true }) : edit()) }, set ? t('开始推送', 'Turn on') : t('设置', 'Set up'))]);
    const got = v.plans.filter((p) => p.at), wait = v.plans.filter((p) => !p.at), names = (l) => l.map((p) => p.name).join(t('、', ', '));
    paint(info, !v.on ? h('p', { className: 'dim' }, set ? t(`开启后推送到 ${v.server}。`, `Sends to ${v.server} when it is on.`) : t('把额度、任务进度和 token 用量推送到你自己搭的 ai-dashboard，在手机上看，要你批准时会提醒。', 'Sends your usage, the progress of tasks and token counts to your own ai-dashboard, to see on the phone. It tells you when an agent needs you.')) : [
      v.error ? h('p', { className: 'red' }, boardProblem(v.error)) : '',
      v.error && v.retryAt ? h('p', { className: 'dim' }, new Date(v.retryAt) - Date.now() < 60000 ? t('马上会自动再试。', 'Tries again in a moment.') : t(`${clock(v.retryAt)} 左右自动再试。`, `Tries again at about ${clock(v.retryAt)}.`), v.okAt ? t(`上次送到是 ${clock(v.okAt)}。`, ` It last worked at ${clock(v.okAt)}.`) : '') : '',
      h('p', {}, v.server, h('span', { className: 'dim' }, [' ', v.device, (LEVELS().find((l) => l[0] === v.level) || [])[1], !v.error && v.okAt ? t(`${clock(v.okAt)} 送到`, `sent at ${clock(v.okAt)}`) : ''].filter(Boolean).join(' · '))),
      !form && v.collector ? h('p', { className: 'dim' }, t('Claude 和 Antigravity 的额度、用量由看板的采集脚本上报。', 'The collector of the dashboard tells the usage of Claude and Antigravity.')) : '',
      form ? '' : h('p', { className: 'dim' }, t('会话上传：', 'About conversations: '), LEVELS().slice(0, LEVELS().findIndex((l) => l[0] === v.level) + 1).map((l) => l[2]).join(t('', ' '))),
      got.length ? h('p', { className: 'dim' }, t('额度已送到：', 'Usage sent: '), got.map((p) => t(`${p.name}（${clock(p.at)} 读到的）`, `${p.name} (read at ${clock(p.at)})`)).join(t('、', ', '))) : '',
      wait.length && !v.error ? h('p', { className: 'dim' }, t(`额度还没送到：${names(wait)}。看板只收 10 分钟内的数字，下次读到时会送去。`, `Usage not sent yet: ${names(wait)}. The dashboard only takes numbers of the last 10 minutes, so this waits for the next reading.`)) : '',
      !form && isPlain(v.server) ? plainNote() : '']);
  }
  const load = async () => {
    try { now = boardState = await api('GET', '/push'); if (d.open) draw(); } catch { /* the page says itself when Tengen is gone */ }
  };
  load();
  const timer = setInterval(load, 3000);
  d.addEventListener('close', () => clearInterval(timer));
}

// ---------- a question of an agent ----------

// optionKind sorts the options of a permission menu.
const optionKind = (o) => (/^yes(, (proceed|run( the)? command|run it|allow( once| (creation|edit|deletion|access)( of this file)?)?|continue|accept|create|make this edit))?( ?\(y\))?$/i.test(o) ? 'once' : /^no\b/i.test(o) ? 'no' : /^yes\b.*(don.t ask again|always|allow (all|any)|(this|the) (session|conversation))/i.test(o) ? 'always' : /^yes\b/i.test(o) ? 'yes' : '');

// optionText says what an option means. The wording of the CLI comes along for
// all that goes further than this one time.
function optionText(o) {
  const kind = optionKind(o);
  if (kind === 'once') return [t('允许', 'Allow')];
  if (kind === 'no') return [t('拒绝', 'Deny')];
  if (kind === 'yes') return /trust/i.test(o) ? [t('信任这个文件夹', 'Trust this folder'), o] : /auto mode/i.test(o) ? [t('允许，并切换到自动模式', 'Allow, and switch to auto mode'), o] : [o];
  if (kind !== 'always') return [o];
  const here = /(conversation|session)/i.test(o), when = here ? t('这次对话里都允许', 'In this conversation, always allow') : t('以后都允许', 'Always allow');
  const begins = o.match(/commands? that starts? with [`'"‘“](.+?)[`'"’”](?= \(|$)/i)?.[1], rule = o.match(/ask again for:? (.+)$/i)?.[1], folder = o.match(/access to (\S+)/i)?.[1];
  if (begins) return [when, o, begins, t(' 开头的命令', ' …')];
  if (rule) return [when, o, rule];
  if (folder) return [when + t('访问', ' access to'), o, folder];
  if (/all edits/i.test(o)) return [when + t('改文件', ' edits'), o];
  if (/non-workspace/i.test(o)) return [when + t('访问文件夹以外的位置', ' access outside of the folder'), o];
  return [when + t('这一类', ' this kind'), o];
}
const optionLabel = (o) => { const [name, , code, rest] = optionText(o); return [name, code ? [' ', h('code', {}, code)] : '', code && rest || '']; };

// readMenu takes the screen of a question apart, as far as it is certain what
// is what. Everything else on it goes into extra or body, so nothing is hidden.
// msg is what the CLI reported besides: the command without the line breaks of
// a narrow terminal.
const wholeOption = (o) => plain([o.label, o.more].filter(Boolean).join(' '));
function readMenu(m, msg = '') {
  const lines = m.text.split('\n').map((l) => l.trimEnd()), opts = m.options.map((o) => optionKind(wholeOption(o)));
  const parts = [];
  let gap = true;
  for (const l of lines) { if (!l.trim()) { gap = true; continue; } if (gap) parts.push([]); parts.at(-1).push(l); gap = false; }
  const flush = (list) => { const n = Math.min(...list.map((l) => l.match(/^\s*/)[0].length)); return list.map((l) => l.slice(n)).join('\n'); };
  const out = { once: opts.filter((o) => o === 'once').length === 1 ? opts.indexOf('once') : -1, no: opts.filter((o) => o === 'no').length === 1 ? opts.indexOf('no') : -1, why: '', extra: [], body: '', kind: '' };
  if (out.once < 0 || out.no < 0 || opts.includes('') || !parts.length) return Object.assign(out, { once: -1, kind: '' });
  const asks = /^(do you want to (proceed|create|make|overwrite|edit|delete|allow)\b.*|(run this command|allow \w+ of this file|allow this \w+))\?$/i;
  if (parts.length > 1 && asks.test(plain(parts.at(-1).join(' ')))) parts.pop();
  // Codex breaks its question where the terminal ends.
  while (parts[0].length > 1 && /^would you like to/i.test(parts[0][0].trim()) && !/\?$/.test(parts[0][0])) parts[0].splice(0, 2, parts[0][0] + ' ' + parts[0][1].trim());
  const head = parts[0][0].trim(), first = parts[0].slice(1);
  const shell = /^(bash|powershell|shell|zsh)( command)?$/i.test(head), file = head.match(/^(create|edit|overwrite|write|delete|update)( to)? (file|notebook)$/i);
  if (shell && parts.length > 1) { // Claude Code
    Object.assign(out, { kind: 'run', why: first.map((l) => l.trim()).join(' '), body: flush(parts[1]), extra: parts.slice(2).map(flush) });
  } else if (file && parts.length > 1) {
    Object.assign(out, { kind: 'file', why: first.map((l) => l.trim()).join(' '), body: parts.slice(1).map(flush).join('\n\n') });
  } else if (/^would you like to run the following command\?$/i.test(head)) { // Codex
    const rest = [first, ...parts.slice(1)].filter((p) => p.length), at = rest.findIndex((p) => /^\s*\$ /.test(p[0]));
    if (at < 0) return Object.assign(out, { once: -1 });
    out.kind = 'run';
    out.body = flush(rest[at]).replace(/^\$ /, '').replace(/^ {2}/gm, '');
    rest.forEach((p, i) => { const text = flush(p); if (i === at || /^Environment: local$/.test(text)) return; if (/^Reason: /.test(text)) out.why = text.slice(8); else out.extra.push(text); });
  } else if (/^requesting permission for:$/i.test(head) && first.length) { // Antigravity
    Object.assign(out, { kind: 'run', body: flush(first), extra: parts.slice(1).map(flush) });
  } else if (parts.length === 1 && /^(\/|[a-z]:\\|~|\.)/i.test(head) && /^\s*\d+\s+[+-]?/.test(first[0] || '')) {
    const why = first.at(-1).match(/^Reason: (.*)/);
    Object.assign(out, { kind: 'file', why: head, body: flush(why ? first.slice(0, -1) : first), extra: why ? [why[0]] : [] });
  } else return Object.assign(out, { once: -1 });
  const said = msg.replace(/^approve [\w-]+: /i, ''), bare = (z) => z.replace(/\s+/g, '');
  // Empty lines in a command are no end of it.
  for (let i = 0, body = out.body; out.kind === 'run' && i < out.extra.length; i++) { body += '\n\n' + out.extra[i]; if (bare(said) === bare(body)) { out.body = body; out.extra.splice(0, i + 1); break; } }
  if (out.kind === 'run' && !out.body.includes('\n\n') && bare(said) === bare(out.body)) out.body = said;
  out.extra = out.extra.map((z) => (/^Reason: outside workspace$/i.test(z) ? t('它在自己的文件夹以外', 'This is outside of its folder') : z));
  out.about = out.kind === 'run' ? plain(out.body) : out.why.replace(/\s+[+-]\d+.*$/, '');
  return out;
}

// ALERTS are words in a command that a user should know of before allowing it.
// Not finding any says nothing: this is only a list of words.
const ALERTS = [
  [() => t('删除文件', 'Deletes files'), /(^|[\s;&|(`"'])(rm|rmdir|del|erase|unlink|shred|rimraf)\s|\bremove-item\b|\brm(Sync|dirSync)\b|\bunlink(Sync)?\(|\brmtree\b/i],
  [() => t('安装软件', 'Installs software'), /\b(npm|pnpm|yarn|bun|pip3?|cargo|gem|apt(-get)?|brew|winget|choco|scoop)\s+(i|install|add|ci|upgrade|update)\b|(^|[\s;&|])(npx|pnpx|bunx|uvx)\s/i],
  [() => t('联网', 'Uses the internet'), /(^|[\s;&|(`])(curl|wget|iwr|irm|ssh|scp|rsync)\s|\binvoke-(webrequest|restmethod)\b|\bgit\s+(push|pull|fetch|clone)\b|https?:\/\/(?!localhost\b|127\.|\[::1\])/i],
  [() => t('改 Git 历史或丢弃改动', 'Rewrites Git history or drops changes'), /\bgit\s+(reset|clean|rebase|checkout\s+--|restore|filter-\w+)\b/i],
  [() => t('结束程序或改系统设置', 'Ends programs or changes the system'), /(^|[\s;&|(`])(sudo|runas|kill|pkill|killall|taskkill|chmod|chown|icacls|schtasks|reg\s+(add|delete)|setx)\s|\bstop-process\b|\bset-executionpolicy\b/i],
];
// readScript sorts a command: its own lines, and the texts it writes into files.
function readScript(body) {
  const parts = [], writes = [], lines = body.split('\n');
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i], here = line.match(/<<-?\s*(['"]?)([A-Za-z_]\w*)\1/), quoted = !here && /@(['"])\s*$/.test(line) && line.match(/@(['"])\s*$/)[1];
    const end = here ? lines.findIndex((l, n) => n > i && l.trim() === here[2]) : quoted ? lines.findIndex((l, n) => n > i && l.startsWith(quoted + '@')) : -1;
    if (end < 0) { if (line.trim()) parts.push({ line }); continue; }
    const to = (line + (quoted ? lines[end] : '')).match(/(?:>>?|\btee\b(?:\s+-a)?|(?:Set|Add)-Content(?:\s+-(?:Literal)?Path)?|Out-File(?:\s+-FilePath)?)\s*(?:"([^"]+)"|'([^']+)'|([^\s;&|<>]+))/i);
    const name = to && (to[1] || to[2] || to[3]).split(/[\\/]/).pop();
    if (name && !writes.includes(name)) writes.push(name);
    parts.push({ line: line + (quoted ? ' … ' + lines[end] : ''), inner: end - i - 1 });
    i = end;
  }
  const own = parts.map((p) => p.line).join('\n'), runs = [...new Set([...own.matchAll(/(?:^|&&|\|\||[;|\n])\s*(?:\w+=\S*\s+)*(node|python3?|py|npm|pnpm|yarn|npx|go|git|cargo|bash|sh|pwsh|powershell|deno|bun|java|dotnet|make)\b(?:\s+(?:"([^"]+)"|'([^']+)'|([\w./\\-]+)))?/g)].map((x) => { const what = (x[2] || x[3] || x[4] || '').split(/[\\/]/).pop(); return x[1] + (what && !what.startsWith('-') ? ' ' + what : ''); }))];
  const alerts = ALERTS.flatMap(([label, find]) => { const l = lines.find((z) => find.test(z)); return l ? [[label(), l.trim()]] : []; });
  return { parts, writes, runs, alerts, count: lines.length };
}
// What Claude Code says about commands that it cannot look through.
const remark = (text) => (/^Rule .*\bsays to ask/i.test(text) ? t('按你设的规则，这条命令要先问你。', 'By your own rule, this command is for you to decide.') : /^\/permissions to update rules/.test(text) ? '' : /can't be (checked|verified|analyzed)|cannot be (checked|verified|analyzed)/i.test(text) ? t('这条命令有一部分，Claude Code 没法在运行前检查。', 'Claude Code cannot check a part of this command before it runs.') : text);
// commandView shows a command so that one can judge it: what is in it first, and
// a long one with the texts it writes folded away.
function commandView(body) {
  const c = readScript(body), long = c.count > 7 || body.length > 420, pre = h('pre', { className: 'cmd' }, h('span', { className: 'dim' }, '$ '), body);
  const names = (l) => l.slice(0, 3).join(t('、', ', ')) + (l.length > 3 ? t(` 等 ${l.length} 个`, ` and ${l.length - 3} more`) : '');
  const facts = [c.writes.length ? t(`写入 ${names(c.writes)}`, `writes ${names(c.writes)}`) : '', c.runs.length ? t(`运行 ${names(c.runs)}`, `runs ${names(c.runs)}`) : ''].filter(Boolean).join(t('，', ', '));
  const alerts = c.alerts.map(([label, line]) => h('p', { className: 'alert1', title: line }, icon('warn'), h('b', {}, label), h('code', { className: 'el' }, line)));
  if (!long) return { alerts, view: [pre] };
  const shown = c.parts.slice(0, 7), rest = c.parts.length - shown.length;
  const brief = h('div', { className: 'cmd brief1' }, shown.map((p) => h('div', {}, h('span', { className: 'ln1' }, p.line), p.inner ? h('span', { className: 'in1' }, t(`${p.inner} 行内容`, `${p.inner} lines`)) : '')), rest > 0 ? h('div', { className: 'dim' }, t(`还有 ${rest} 行`, `${rest} more lines`)) : '');
  const more = h('button', { type: 'button', className: 'more1', 'aria-expanded': 'false', onclick: () => { const on = more.getAttribute('aria-expanded') !== 'true'; more.setAttribute('aria-expanded', String(on)); if (on) { brief.replaceWith(pre); pre.scrollTop = 0; } else pre.replaceWith(brief); label.textContent = on ? t('收起', 'Show less') : t(`看完整命令（${c.count} 行）`, `See the whole command (${c.count} lines)`); } });
  const label = h('span', {}, t(`看完整命令（${c.count} 行）`, `See the whole command (${c.count} lines)`));
  more.append(label);
  return { facts, alerts, view: [brief, more] };
}

// readQuestion finds the question itself among the lines above the answers.
function readQuestion(text) {
  const parts = text.split(/\n\s*\n/).map((p) => p.trim()).filter(Boolean), counted = text.match(/Question (\d+)\/(\d+): ([\s\S]+)$/);
  if (counted) return { ask: counted[3].trim(), step: counted[2] > 1 ? [counted[1], counted[2]] : null, rest: '' };
  // Claude Code has a line with a name for each question above it.
  const tabs = parts.length > 1 && !parts[0].includes('\n') && /[☐☒☑✔✓←→·]|^(Ask|Question)\b/.test(parts[0]);
  return { ask: parts.at(-1) || '', step: null, rest: parts.slice(tabs ? 1 : 0, -1).join('\n\n') };
}

const answerMenu = (el, y, choice, verdict, about) => act(el, () => api('POST', `/terminals/${y.id}/answer`, { menu: y.menu.id, option: 0, ...choice, verdict, about }));

// What the user has ticked or written so far. A card is drawn again when the
// language changes or the window is loaded anew, and must not lose it.
const drafts = new Map();

// askCard shows the menu in which y waits. A permission is a sentence, what it
// is about, and two buttons; a question is a list of answers.
function askCard(y) {
  const m = y.menu, own = y.id + m.id, read = readMenu(m, y.status.msg), question = y.status.kind === 'question' || read.once < 0, seen = Date.now();
  if (!drafts.has(own)) { if (drafts.size > 50) drafts.clear(); drafts.set(own, { on: new Set(m.options.flatMap((o, i) => (o.on && !o.write ? [i] : []))), text: '' }); }
  const draft = drafts.get(own), write = m.options.some((o) => o.write), name = h('b', {}, roleName(y));
  const el = h('section', { className: 'ask', tabIndex: -1, 'data-id': y.id, role: 'group' });
  const stops = () => [...el.querySelectorAll('button, input, textarea')];
  const answer = async (choice, verdict, about) => {
    stops().forEach((b) => { b.disabled = true; });
    el.classList.add('sending');
    const again = () => { el.classList.remove('sending'); stops().forEach((b) => { b.disabled = false; }); ready?.(); };
    if (!await answerMenu(null, y, choice, verdict, about)) return again();
    drafts.delete(own);
    // If it stays, the answer was lost on the way.
    setTimeout(() => { if (el.isConnected && state.terminals.find((z) => z.id === y.id)?.menu?.id === m.id) again(); }, 4000);
  };
  let ready = null;
  const cli = button('term', t('在命令行里看', 'See the command line'), () => { if (y.parent) openHelper(y.id, 'cli'); else if (sideBySide()) { view.face = 'cli'; render(); } else setPanel('cli'); });
  const top = (what, more) => h('header', {}, agentIcon(y.agent), h('span', { className: 'el' }, name, ' ', what), h('span', { className: 'g1' }), more || '', cli);
  const at = wsOf(y.workspaceId), places1 = at ? placesOf(at) : [];
  // Claude Code asks about each folder that it gets besides its own.
  const bare = m.text.replace(/\s+/g, ''), into = /Addinganewdirectory/i.test(bare) && places1.find((p) => bare.includes(p.path)), no1 = m.options.findIndex((o) => /^no\b/i.test(o.label)), yes1 = m.options.findIndex((o) => /^yes\b/i.test(o.label));
  if (into && no1 >= 0 && yes1 >= 0) {
    const what = placeOf(repoOf(into));
    el.setAttribute('aria-label', t(`信任 ${what} 吗`, `Trust ${what}?`));
    el.append(top(t('问你一件事', 'asks you')), h('p', { className: 'q0' }, t(`信任 ${what} 这个仓库吗？`, `Do you trust the repository ${what}?`)),
      h('p', { className: 'why' }, t('信任后，它能读取、修改和运行里面的文件。只对这个对话有效；单独在这个仓库里用过一次 Claude Code 并选择信任，以后就不再问。', 'It can then read, change and run files in it. This holds for this conversation. Once you have used Claude Code in this repository alone and trusted it there, it does not ask again.')),
      h('footer', {}, h('span', { className: 'yesno' }, h('button', { type: 'button', className: 'btn q', onclick: () => answer({ option: no1 }, 'deny', what) }, t('不信任，停下', 'No, stop')), h('button', { type: 'button', className: 'btn p', onclick: () => answer({ option: yes1 }, 'allow', what) }, t('信任并继续', 'Trust it and go on')))));
    return el;
  }
  const mine = places1.some((p) => asksFirst(repoOf(p), m.text + '\n' + (y.status.msg || '')));
  const judge = (y.judge || mine) && h('p', { className: 'why note3' }, mine && y.judge !== 'lead' ? t('你设过：这类命令一律先问你。', 'You have set that such commands are for you to decide.') : y.judge === 'lead' ? t('负责人正在判断。你也可以直接决定。', 'The lead is deciding. You can do so yourself.') : y.judge === 'risk' ? t('这一步可能有风险，只能由你决定。', 'This may do harm, so only you can decide.') : y.judge === 'late' ? t('负责人一直没有决定，请你来定。', 'The lead has not decided. Please do.') : y.judge === 'unsure' ? t('负责人拿不准，请你来定。', 'The lead is not sure. Please decide.') : t('负责人请你决定：', 'The lead asks you: ') + y.judge);
  const cut = m.cut ? h('p', { className: 'amb warn1' }, t('内容较长，上面还有一部分没有显示。请在命令行里看完整内容再决定。', 'This is longer than shown. See all of it in the command line before you decide.')) : '';

  if (!question) {
    const about = read.about || saidBy(y), always = m.options.map((o, i) => [wholeOption(o), i]).filter(([o]) => !['once', 'no'].includes(optionKind(o)));
    const main = always.find(([o]) => optionKind(o) === 'always'), others = always.filter((a) => a !== main);
    const tick = main && h('input', { type: 'checkbox' });
    const what = read.kind === 'file' ? t('想改动一个文件', 'wants to change a file') : t('想运行一条命令', 'wants to run a command');
    const cmd = read.kind === 'run' && read.body ? commandView(read.body) : null, why = read.why || (read.kind === 'run' && m.why) || cmd?.facts || '';
    const yes = h('button', { type: 'button', className: 'btn' + (m.cut || cmd?.alerts.length ? '' : ' p'), onclick: () => (tick?.checked ? answer({ option: main[1] }, 'always', about) : answer({ option: read.once }, 'allow', about)) }, t('允许', 'Allow'), h('span', { className: 'k1' }, '↵'));
    el.setAttribute('aria-label', `${roleName(y)} ${what}`);
    el.append(top(what), why ? h('p', { className: 'why' + (read.kind === 'file' ? ' mono' : ' say1') }, why) : '', cmd?.facts && why !== cmd.facts ? h('p', { className: 'why' }, cmd.facts) : '', cut, ...(cmd?.alerts || []),
      ...(cmd ? cmd.view : []), read.body && !cmd ? h('div', { className: 'cmd dif' }, read.body.split('\n').map((l) => { const sign = l.match(/^\s*\d+\s*([+-])/)?.[1]; return h('div', { className: sign === '+' ? 'add' : sign === '-' ? 'del' : '' }, l || ' '); })) : '',
      ...read.extra.filter((x) => remark(x) && !(mine && /^Rule /.test(x))).map((x) => h('p', { className: 'why note3', title: x }, remark(x))), judge || '',
      h('footer', {}, main ? h('label', { className: 'check', title: main[0] }, tick, h('span', {}, optionLabel(main[0]))) : '',
        others.length ? button('pick', t('更多选择', 'More choices'), (e) => menuOf(e.currentTarget, others.map(([o, i]) => ['', h('span', { title: o }, optionLabel(o)), () => answer({ option: i }, optionKind(o) === 'always' ? 'always' : 'allow', about)]))) : '',
        h('span', { className: 'yesno' }, h('button', { type: 'button', className: 'btn q', onclick: () => answer({ option: read.no }, 'deny', about) }, t('拒绝', 'Deny')), yes)));
    el.addEventListener('keydown', (e) => { if (e.key === 'Enter' && e.target === el && !m.cut && Date.now() - seen > 700) { e.preventDefault(); yes.click(); } });
    return el;
  }

  const asked = y.status.kind === 'question', q = asked ? readQuestion(m.text) : null, about = q ? plain(q.ask) : saidBy(y);
  const said = (list, text) => `${about} → ${[...list.map((i) => m.options[i].label), text].filter(Boolean).join(t('、', ', '))}`;
  const pick = (i) => { const kind = asked ? '' : optionKind(wholeOption(m.options[i])); answer({ option: i }, asked ? 'answer' : kind === 'no' ? 'deny' : kind === 'always' ? 'always' : kind ? 'allow' : 'answer', asked ? said([i]) : about || m.options[i].label); };
  const send = () => { const text = draft.text.trim(); if (m.multi ? draft.on.size || text : text) answer({ options: [...draft.on].sort(), text }, 'answer', said([...draft.on].sort(), text)); };
  const line = write && h('textarea', { rows: 1, value: draft.text, 'aria-label': t('自己写答案', 'Your own answer'), placeholder: m.multi ? t('还想补充什么？', 'Anything to add?') : t('自己写…', 'Write your own…'), oninput: (e) => { draft.text = e.target.value; ready(); }, onkeydown: (e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); } e.stopPropagation(); } });
  const go = m.multi || write ? h('button', { type: 'button', className: 'btn p', onclick: send }) : null;
  ready = go && (() => { const n = draft.on.size + !!draft.text.trim(); go.disabled = !n; paint(go, m.multi ? t(`提交${n ? ` ${n} 项` : ''}`, `Submit${n ? ' ' + n : ''}`) : t('发送', 'Send'), h('span', { className: 'k1' }, '↵')); go.hidden = !m.multi && !n; });
  let n = 0;
  const rows = m.options.flatMap((o, i) => {
    if (o.write) return [];
    const key = ++n;
    if (m.multi) return [h('label', { className: 'opt1', 'data-n': key }, h('input', { type: 'checkbox', checked: draft.on.has(i), onchange: (e) => { if (e.target.checked) draft.on.add(i); else draft.on.delete(i); ready(); } }), h('span', {}, o.label, o.more ? h('small', {}, o.more) : ''))];
    const [label, original] = asked ? [o.label] : optionText(wholeOption(o));
    return [h('button', { type: 'button', className: 'opt1', 'data-n': key, onclick: () => pick(i) }, h('span', { className: 'n1' }, String(key)), h('span', {}, asked ? label : optionLabel(wholeOption(o)), asked ? (o.more ? h('small', {}, o.more) : '') : original ? h('small', {}, original) : ''))];
  });
  el.setAttribute('aria-label', about || roleName(y));
  el.append(top(asked ? t('问你', 'asks you') : stateText(y), q?.step ? h('span', { className: 'dim' }, t(`第 ${q.step[0]} 题，共 ${q.step[1]} 题`, `${q.step[0]} of ${q.step[1]}`)) : ''),
    ...(q ? [q.rest ? h('pre', { className: 'why' }, q.rest) : '', h('p', { className: 'q0' }, q.ask)] : m.text ? [h('pre', { className: 'cmd' }, m.text.trim())] : []), judge || '', cut,
    h('div', { className: 'opts1' }, rows, line && !m.multi ? h('div', { className: 'opt1 own1' }, h('span', { className: 'n1' }, String(++n)), line, go) : ''),
    m.multi ? h('footer', {}, line || h('span', { className: 'g1' }), go) : '');
  ready?.();
  el.addEventListener('keydown', (e) => {
    if (e.target.matches('textarea') || e.ctrlKey || e.metaKey || e.altKey || Date.now() - seen < 700) return;
    if (/^[1-9]$/.test(e.key)) { const to = el.querySelector(`[data-n="${e.key}"]`) || +e.key === n && line; if (to) { e.preventDefault(); if (to === line) line.focus(); else to.click(); } }
    if (e.key === 'Enter' && e.target === el && m.multi && !go.disabled) { e.preventDefault(); send(); }
  });
  return el;
}

// ---------- beside the work ----------

// isOrder tells a command for a CLI from the path of a file, like IsCommand in Go.
const isOrder = (text) => /^\/[a-z][a-z-]*(\s|$)/.test(text);
// ownOrders are commands of the CLIs that save work and open no menu there. words
// say the same to an agent that is only now called in.
const ownOrders = (agent) => [
  { name: 'goal', more: t('在 /goal 后面写上要做到什么程度', 'Write what is to be achieved behind /goal'), hint: t('定一个目标，做到完成为止', 'Set a goal, and it works until that is reached'), words: t('把下面的目标做到完全完成为止，中途不要停下来：', 'Work until this goal is completely reached, without stopping on the way:') },
  ...({
    claude: [{ name: 'code-review', hint: t('检查这次的改动有没有错', 'Look for bugs in the changes'), words: t('检查这次的改动，找出会出错的地方。', 'Review the changes and look for bugs.') },
      { name: 'simplify', hint: t('把改过的代码理顺、去掉多余的', 'Clean up the changed code'), words: t('把这次改过的代码理顺，去掉重复和多余的部分，功能保持不变。', 'Clean up the changed code without changing what it does.') },
      { name: 'verify', hint: t('真的运行一遍，确认改动有效', 'Run it to see that the change works'), words: t('真的运行一遍，确认这次的改动有效。', 'Run it to see that the change works.') }],
    codex: [{ name: 'review', hint: t('检查这次的改动有没有错', 'Look for bugs in the changes'), usual: t('检查这个分支相对原分支的全部改动，包括还没提交的，找出会出错的地方', 'Review all changes of this branch against the one it came from, also those that are not committed, and look for bugs'), words: t('检查这次的改动，找出会出错的地方。', 'Review the changes and look for bugs.') }],
    antigravity: [{ name: 'grill-me', more: t('在 /grill-me 后面写上想做的事', 'Write what you have in mind behind /grill-me'), hint: t('动手前先把需求问清楚', 'It asks until the plan is clear'), words: t('先别动手，一个一个问我问题，把需求问清楚：', 'Do not begin yet. Ask me one question after the other until the plan is clear:') }],
  })[agent] || []].map((p) => ({ ...p, agent, own: true, label: '/' + p.name }));
const EFFORTS = { claude: ['low', 'medium', 'high', 'xhigh', 'max'], codex: ['low', 'medium', 'high', 'xhigh'] };
const usualWord = /^(default|auto|reset|默认|0)$/i;
// ordersOf are the commands with a slash for x. Those with run are carried out by
// Tengen itself. talk is the conversation if they are for the agent it is with:
// then the model that is chosen there counts, and more can be done.
function ordersOf(x, talk) {
  if (!x || !['claude', 'codex', 'antigravity'].includes(x.agent)) return [];
  const c = talk ? talk.choice : { agent: x.agent }, set = c.agent === x.agent && ['claude', 'codex'].includes(x.agent), room = x.context?.room || 1e6;
  const later = () => (look(x) === 'working' ? t('，它下次启动时生效', ', from its next start on') : t('，下一条消息起生效', ', from the next message on'));
  const now = x.compactAt || x.context?.at, steps = [100, 150, 200, 300, 400, 600, 800].filter((k) => k * 1000 < room).map((k) => [k + 'k', x.compactAt === k * 1000 ? t('现在的设定', 'Set now') : '']);
  const general = [
    { name: 'btw', more: t('在 /btw 后面写上要问的话', 'Write your question behind /btw'), shows: true, hint: t('顺便问一句，不打断它，也不进入对话', 'Ask on the side, without disturbing its work'), run: (rest) => askBeside(x, rest) },
    { name: 'compact', shows: true, hint: x.agent === 'claude' ? t('压缩上下文，后面可以写要保留什么', 'Summarize its context. Add what to keep') : t('压缩上下文，腾出空间', 'Summarize its context to make room'), run: (rest) => compact(x, rest) },
    set && { name: 'autocompact', args: [...steps, ['default', x.compactAt ? t('按工具默认', 'As usual') : t('按工具默认，现在的设定', 'As usual, set now')]], hint: t('上下文到多少自动压缩', 'When its context is summarized by itself') + (now ? t(`，现在 ${short(now)}`, `, now ${short(now)}`) : ''), run: async (rest) => {
      const m = rest.toLowerCase().replace(/[,，\s]/g, '').match(/^(\d+(?:\.\d+)?)([km万]?)$/), at = usualWord.test(rest) ? 0 : m ? Math.round(m[1] * ({ k: 1e3, m: 1e6, 万: 1e4 }[m[2]] || 1)) : NaN;
      if (!(at === 0 || at >= 1e5 && at <= 2e6)) { toast(t('写成 /autocompact 200k 这样，最少 100k，default 是按工具默认', 'Write it like /autocompact 200k. The least is 100k, and default is as usual'), true); return 'kept'; }
      await api('PUT', `/terminals/${x.id}/compact`, { at });
      toast((at ? t(`${gap(roleName(x)).trimStart()}到 ${short(at)} 时自动压缩`, `${roleName(x)} summarizes at ${short(at)}`) : t(`${gap(roleName(x)).trimStart()}按工具默认自动压缩`, `${roleName(x)} summarizes as usual`)) + later());
    } },
    set && { name: 'effort', args: [...EFFORTS[x.agent].map((v) => [v, x.effort === v ? t('现在的设定', 'Set now') : '']), ['default', x.effort ? t('按工具默认', 'As usual') : t('按工具默认，现在的设定', 'As usual, set now')]], hint: t('思考多深，只管这个对话', 'How much it thinks, here only') + (x.effort ? t(`，现在 ${x.effort}`, `, now ${x.effort}`) : ''), run: async (rest) => {
      const v = usualWord.test(rest) ? '' : rest.toLowerCase();
      if (v && !EFFORTS[x.agent].includes(v) || !rest) { toast(t(`可以选 ${EFFORTS[x.agent].join('、')}，或 default`, `Choose ${EFFORTS[x.agent].join(', ')} or default`), true); return 'kept'; }
      await api('PUT', `/terminals/${x.id}/effort`, { effort: v });
      toast((v ? t(`${gap(roleName(x)).trimStart()}的思考深度改为 ${v}`, `${roleName(x)} thinks with effort ${v}`) : t(`${gap(roleName(x)).trimStart()}的思考深度按工具默认`, `${roleName(x)} thinks as usual`)) + later());
    } },
    talk && { name: 'model', hint: t('换下一条消息用的型号', 'Choose the model for the next message'), run: () => { setTimeout(() => talk.box.right.querySelector('.pill:not(.plan)')?.click()); } },
    talk && !x.team?.length && canPlan(c.agent) && { name: 'plan', more: t('在 /plan 后面写上要做的事', 'Write what is to be done behind /plan'), shows: true, hint: t('先只出计划，你同意了再动手', 'Only a plan until you approve'), run: (rest) => { talk.picked = { ...c, plan: true }; return talk.say(rest); } },
  ];
  const own = ownOrders(c.agent), goal = own.find((p) => p.name === 'goal');
  // To give a goal up it has to stop first. Antigravity then has none any more.
  if (c.agent === x.agent) goal.end = async () => { if (look(x) === 'working') { await api('POST', `/terminals/${x.id}/interrupt`); for (let i = 0; i < 40 && look(state.terminals.find((y) => y.id === x.id) || x) === 'working'; i++) await new Promise((r) => setTimeout(r, 200)); } if (x.agent !== 'antigravity') await api('POST', x.parent ? `/terminals/${x.id}/say` : `/workspaces/${x.workspaceId}/chat`, { text: '/goal clear' }); toast(t('目标已取消', 'The goal is given up')); };
  return [...general.filter(Boolean).map((p) => ({ ...p, agent: x.agent, label: '/' + p.name })), ...own];
}
const askBeside = (x, text) => api('POST', `/terminals/${x.id}/aside`, { text });
const compact = (x, keep = '') => api('POST', `/terminals/${x.id}/compact`, { keep });

async function closeAside(x, a, closed) {
  await api('PUT', `/terminals/${x.id}/aside`, { at: a.at, closed });
  if (closed) toast(t('已关掉这条顺便问', 'Closed'), false, [t('撤销', 'Undo'), () => act(null, () => closeAside(x, a, false))]);
}
// asideCard is a question on the side with its answer.
const asideCard = (a, x) => h('div', { className: 'btw1' }, h('div', { className: 'aq' }, h('span', { className: 'dim' }, t('顺便问', 'On the side')), h('span', { className: 'aqt g1' }, a.ask), a.error || a.answer ? button('x', t('关掉', 'Close'), (e) => act(e.currentTarget, () => closeAside(x, a, true))) : ''),
  a.error ? h('p', { className: 'red' }, explain(a.error)) : a.answer ? [h('div', { className: 'an' }, markdown(a.answer, h)), h('div', { className: 'by' }, h('span', {}, agentName(x.agent)), h('span', {}, when(a.at)), button('copy', t('复制', 'Copy'), (e) => act(e.currentTarget, () => navigator.clipboard.writeText(a.answer), t('已复制', 'Copied'))))] : h('div', { className: 'aw dim' }, mark('working', '', x.agent), t('正在回答，原来的工作不受影响', 'Answers while its work goes on')));

// fullness is how much of its context an agent has filled, up to where it makes
// a summary by itself.
function fullness(x) {
  const c = x.context, to = c?.at || c?.room;
  return c && to ? Math.min(100, Math.round(100 * c.used / to)) : null;
}
// gauge shows that as a ring. What it means comes up when one points at it.
function gauge(x, small) {
  if (x.compacting) return h('span', { className: 'gauge', title: t('正在压缩上下文', 'Summarizes its context') }, mark('working', '', x.agent), small ? '' : h('span', { className: 'dim' }, t('正在压缩', 'Summarizing')));
  if (!x.context) return '';
  const n = fullness(x);
  return h('span', { className: 'gauge' + (n >= 90 ? ' red' : n >= 75 ? ' amb' : ''), 'data-id': x.id, role: 'img', ...(small ? {} : { tabIndex: 0 }), 'aria-label': t(`${gap(roleName(x)).trimStart()}的上下文：`, `${roleName(x)}, context: `) + filled(x).join(t('，', ', ')) }, h('i', { className: 'ring', style: `--n:${n ?? 0}` }), h('span', {}, n == null ? short(x.context.used) : n + '%'));
}
const filled = (x) => {
  const c = x.context, n = fullness(x), used = short(c.used);
  return [n == null ? '' : t(`${n}% 已用（剩余 ${100 - n}%）`, `${n}% used (${100 - n}% left)`), c.at ? t(`已用 ${used}，到 ${short(c.at)} 自动压缩`, `${used} used, summarized at ${short(c.at)}`) : c.room ? t(`已用 ${used}，共 ${short(c.room)}`, `${used} of ${short(c.room)} used`) : t(`已用 ${used}`, `${used} used`)].filter(Boolean);
};
const ctxTip = h('div', { className: 'ctxt', role: 'tooltip', popover: 'manual' });
function showContext(at) {
  const x = at && state.terminals.find((y) => y.id === at.dataset.id);
  if (!x?.context) { if (ctxTip.isConnected && ctxTip.matches(':popover-open')) ctxTip.hidePopover(); ctxTip.of = null; return; }
  const [first, ...more] = filled(x);
  paint(ctxTip, h('span', { className: 'dim' }, t(`${gap(roleName(x)).trimStart()}的上下文`, `Context of ${roleName(x)}`)), h('b', {}, first), more.map((s) => h('span', {}, s)));
  (at.closest('dialog') || document.body).append(ctxTip);
  ctxTip.showPopover();
  const a = at.getBoundingClientRect(), box = ctxTip.getBoundingClientRect();
  ctxTip.style.left = Math.max(8, Math.min(a.left + a.width / 2 - box.width / 2, innerWidth - box.width - 8)) + 'px';
  ctxTip.style.top = (a.top - box.height - 8 > 8 ? a.top - box.height - 8 : a.bottom + 8) + 'px';
  ctxTip.of = x.id;
}
// The ring is drawn again all the time, so the page listens for it.
for (const kind of ['pointerover', 'focusin']) document.addEventListener(kind, (e) => { const at = e.target.closest?.('.gauge[data-id]'); if (kind === 'focusin' && !at?.matches(':focus-visible')) return; if (at ? ctxTip.of !== at.dataset.id : ctxTip.of) showContext(at); });
for (const kind of ['pointerdown', 'scroll', 'focusout']) document.addEventListener(kind, (e) => { if (ctxTip.of && !(kind === 'pointerdown' && e.target.closest?.('.gauge[data-id]'))) showContext(null); }, true);
document.documentElement.addEventListener('pointerleave', () => showContext(null));

// ---------- how a team works together ----------

const RANGES = [30, 60, 120, 180, 300, 600, 1200, 1800, 3600, 7200, 14400];

// Lane is one member of a round: when it worked along the line of time, and
// what it does. It is also the way to its conversation.
class Lane {
  constructor(id) {
    this.track = h('span', { className: 'trk' });
    this.line = swapper('ln3');
    this.name = h('b', { className: 'el' });
    this.kind = h('small', { className: 'el dim' });
    this.icon = h('span', { className: 'ic1' });
    this.took = h('span', { className: 'num' });
    this.sig = h('span', { className: 'stm' });
    this.full = h('span', { className: 'full' });
    this.el = h('button', { type: 'button', className: 'lane', 'data-id': id, onclick: () => { const y = state.terminals.find((z) => z.id === id); if (y?.parent) openHelper(id); else setPanel('cli'); } }, this.icon, h('span', { className: 'lnm' }, this.name, this.kind), h('span', { className: 'lmid' }, this.track, this.line), this.took, this.full, this.sig);
    this.el.lane = this;
  }
  draw({ y, depth, bars, now, took, tokens, on }) {
    const boss = depth && state.terminals.find((z) => z.id === y.parent);
    this.el.className = `lane ${y.agent}`;
    this.el.dataset.s = now.s;
    this.el.toggleAttribute('data-slow', !!now.slow);
    paint(this.full, on == null ? '' : gauge(y, true));
    this.el.setAttribute('aria-current', String(!!on));
    this.el.title = boss ? t(`${roleName(boss)} 的帮手`, `Helper of ${roleName(boss)}`) : agentName(y.agent) + (y.model ? ' · ' + modelLabel(y.agent, y.model) : '') + (y.why ? (lang === 'zh' ? '，' : ', ') + y.why : '');
    const home = wsOf(y.workspaceId), several = home && !home.with && placesOf(wsOf(topOf(y).workspaceId) || home).length > 1;
    this.kind.textContent = [several && y.parent ? placeOf(repoOf(home)) : '', y.why ? modelOf(y) : ''].filter(Boolean).join(' · ');
    paint(this.icon, agentIcon(y.agent));
    this.name.textContent = roleName(y);
    this.name.parentNode.style.paddingInlineStart = depth ? depth * 10 + 'px' : '';
    paint(this.track, bars.map(([cls, a, b]) => h('i', { className: cls + (b == null ? ' open' : ''), style: `--a:${a.toFixed(1)};` + (b == null ? '' : `--b:${b.toFixed(1)}`) })));
    swap(this.line, (now.about && now.s === 'asking' ? t('问负责人：', 'Asks the lead: ') + now.about : now.text) || '');
    this.line.classList.toggle('code', !!now.code);
    paint(this.took, took, tokens ? h('small', { title: tokenHint(tokens) }, short(tokens.in + tokens.out)) : '');
    paint(this.sig, now.s === 'working' ? mark('working', stateText(y), y.agent) : mark({ waiting: 'idle', asking: 'idle' }[now.s] || now.s, now.text));
    return this.el;
  }
}

// nodes stands below the lanes, with the moments that the team can go back to.
function nodes(node, x, r, sec) {
  // One that has only just come is still being marked.
  const at = (x.log || []).filter((e) => (e.mark || ['done', 'merge'].includes(e.kind) && Date.now() - ms(e.at) > 15000) && ms(e.at) >= r.from - 1000 && ms(e.at) < r.next), can = r.team && READABLE.includes(x.agent) && !wsOf(x.workspaceId)?.main, key = JSON.stringify([can, r.last, at.map((e) => [e.mark, sec(ms(e.at)).toFixed(1)]), r.from, at.map((e) => state.terminals.find((z) => z.id === e.helper)?.name), lang]);
  const el = node || h('div', { className: 'rail1' }), talk = () => talks.get(x.workspaceId);
  el.hidden = !can || !at.length && !r.last;
  if (el.key === key) return el;
  el.key = key;
  // All moments, also those of the user, are behind the arrow.
  const all = button('undo', at.length ? t('列出整个团队可以退回的位置', 'All moments that the team can go back to') : t('列出可以退回的位置。帮手交回后，右边会出现圆点，点它就能退回到那一刻', 'All moments to go back to. When a helper hands over, a dot comes up here that goes back to then'), (e) => momentsCard(talk(), e.currentTarget), { className: 'ib rback' });
  paint(el, all, h('span'),
    h('span', { className: 'dots' }, at.map((e, i) => { const m = { mark: e.mark, kind: e.kind, helper: e.helper }, who = state.terminals.find((z) => z.id === e.helper), left = `left:max(${at.slice(Math.max(0, i - 5), i + 1).reverse().map((q, k) => `${sec(ms(q.at)).toFixed(1)} / var(--range) * 100% + ${k * 13}px`).join(',')})`; if (!e.mark) return h('span', { className: 'dot1 miss', style: left, title: atMoment(m) + '\n' + t('这一刻没能记下来，退不到这里', 'This moment was not kept, so the team cannot go back to it') }); return h('button', { type: 'button', className: `dot1 ${e.kind} ${who?.agent || ''}`, style: left, title: atMoment(m), 'aria-label': t('退回到', 'Go back to') + ' ' + atMoment(m), onclick: (e) => backCard(talk(), m, e.currentTarget) }); })), h('span', { className: 'num' }), h('span', { className: 'full' }));
  return el;
}

// Flow shows the members of a team round by round, and below the conversation
// of the helper that is chosen.
class Flow {
  constructor() {
    this.title = h('div', { className: 'fb', role: 'tablist' });
    this.wait = h('div', { className: 'wait2' });
    this.now = h('div', { className: 'plane' });
    this.past = h('div', { className: 'pasts' });
    this.low = h('div', { className: 'low' });
    this.lanes = h('div', { className: 'lanes2' }, this.now, this.past);
    this.el = h('div', { className: 'side2' }, this.title, this.wait, this.lanes, this.low);
    this.open = new Set(); // earlier rounds
    this.shows = null; // the helper whose conversation is on the page
    this.halts = new Map(); // since when a helper waits for the user
    this.auto = null; // whom the page shows by itself, until the user chooses
    this.over = 0; // since when somebody else should be shown
    this.touched = 0;
    for (const kind of ['keydown', 'pointerdown', 'wheel']) this.low.addEventListener(kind, () => { this.touched = Date.now(); }, { passive: true, capture: true });
  }

  // follow finds the helper to show if the user has chosen none: whoever works,
  // and of several the one that started first. It stays until that one is done,
  // and a moment longer. Whoever waits for permission is asked about beside the
  // lead, so only one that needs its command line comes to the front.
  follow(rows) {
    clearTimeout(this.timer);
    const from = ({ y, spans }) => spans.at(-1)?.a || ms(began(y)), till = ({ y, spans }) => Math.max(...spans.map((s) => s.b), ms(began(y)));
    const works = ({ y }) => ['working', 'asking'].includes(atWork(y).s), waits = ({ y }) => look(y) === 'blocked';
    const stuck = (z) => waits(z) && !z.y.menu && Date.now() - (this.halts.get(z.y.id) || Date.now()) > 2000;
    const first = (list, by) => list.reduce((a, z) => (a && by(a) <= by(z) ? a : z), null);
    const now = rows.find((z) => z.y.id === this.auto);
    const want = now && stuck(now) ? now : rows.find(stuck) || (now && (works(now) || waits(now)) ? now : first(rows.filter(works), from) || (now ? null : rows.find(waits)) || first(rows, (z) => -till(z)));
    if (rows.some((z) => waits(z) && !z.y.menu && !stuck(z))) this.timer = setTimeout(render, 2100); // to see if it is stuck
    if (!now || want === now) { this.over = 0; return this.auto = want?.y.id || null; }
    this.over ||= Date.now();
    const left = stuck(want) ? 0 : 3000 - (Date.now() - this.over);
    if (left > 0 || this.held(now.y)) { this.timer = setTimeout(render, Math.max(left, 1000)); return this.auto; }
    this.over = 0;
    return this.auto = want.y.id;
  }

  // held is true while the user does something with the conversation on the page.
  held(y) {
    const talk = talkOf(helperOf(y)), picked = getSelection();
    return !!talk.box.value.trim() || !talk.follow.on || Date.now() - this.touched < 5000 || !picked.isCollapsed && this.low.contains(picked.anchorNode);
  }

  // rounds puts the helpers to the request for which they worked.
  rounds(x, lead, crew) {
    const out = [];
    for (const y of lead.turns || []) if (isWake(y.ask) && out.length) out.at(-1).to = ms(y.end); else out.push({ ask: y.ask, from: ms(y.start), to: ms(y.end) });
    if (!out.length) out.push({ ask: x.prompt, from: ms(began(x)), to: 0 });
    out.forEach((r, i) => {
      r.next = out[i + 1]?.from || Infinity;
      const inside = (at) => (i === 0 || at >= r.from - 1000) && at < r.next - 1000;
      const spans = (y, turns) => (turns || []).filter((z) => inside(ms(z.start) || ms(y.createdAt))).map((z) => ({ z, a: ms(z.start) || ms(y.createdAt), b: ms(z.end) }));
      r.rows = [{ y: x, depth: 0, spans: spans(x, lead.turns) }, ...crew.map(({ y, depth }) => ({ y, depth, spans: spans(y, talkOf(helperOf(y)).turns) })).filter((z) => z.spans.length || inside(ms(z.y.createdAt)))];
      r.team = r.rows.length > 1;
      r.last = i === out.length - 1;
    });
    return out;
  }

  draw(el, r, x) {
    // Helpers may go on with an earlier request while the lead has a new one.
    const busy = ({ y, spans }) => ['working', 'blocked'].includes(look(y)) && (r.last || y !== x && ms((talkOf(helperOf(y)).turns || []).at(-1)?.start) === spans.at(-1)?.a);
    const live = r.rows.some(busy);
    const end = live ? Date.now() : Math.max(r.from + 1000, ...r.rows.flatMap((z) => z.spans.map((s) => s.b)));
    const sec = (at) => Math.max(0, (at - r.from) / 1000), total = sec(end);
    el.style.setProperty('--range', live ? RANGES.find((n) => n >= total + 2) || total * 1.2 : total);
    el.classList.toggle('live', live);
    if (live) el.dataset.from = r.from; else delete el.dataset.from;
    el.style.setProperty('--now', live ? total + 1 : total);
    keep(el, r.rows.map((row) => {
      const { y, depth, spans } = row, s = look(y), going = busy(row), bars = [];
      spans.forEach(({ z, a, b }, i) => {
        const open = going && i === spans.length - 1;
        bars.push(['w', sec(a), open ? null : sec(Math.max(a, b))]);
        for (const p of (z.steps || []).filter((p) => p.at && !['say', 'you'].includes(p.kind)).slice(-60)) bars.push(['t', sec(ms(p.at)), sec(ms(p.at))]);
      });
      if (going && !spans.length) bars.push(['w', sec(ms(began(y))), null]);
      let since = 0; // from a question to its answer
      for (const e of (state.terminals.find((z) => z.id === y.parent)?.log || []).filter((e) => e.helper === y.id && ms(e.at) >= r.from - 1000 && ms(e.at) < r.next)) { if (e.kind === 'ask') since = ms(e.at); else if (since) { bars.push(['h', sec(since), sec(ms(e.at))]); since = 0; } }
      if (since && going) bars.push(['h', sec(since), null]);
      if (s === 'blocked') { if (!this.halts.has(y.id)) this.halts.set(y.id, Date.now()); if (live) bars.push(['h need', sec(this.halts.get(y.id)), null]); } else this.halts.delete(y.id);
      const now = r.last || going ? atWork(y) : { s: 'done', text: gist(spans.at(-1)?.z.answer) || t('没有回答', 'No answer') };
      const took = going ? timer(new Date(spans.at(-1)?.a || ms(began(y))).toISOString()) : spans.length ? span(spans.reduce((n, z) => n + Math.max(0, z.b - z.a), 0)) : '';
      return [y.id, {}, (node) => (node?.lane || new Lane(y.id)).draw({ y, depth, bars, now, took, tokens: tokensOf(spans.map(({ z }) => z)), on: el === this.now ? this.shows === y.id : null })];
    }).concat([['rail', {}, (node) => nodes(node, x, r, (at) => Math.min(total, sec(at)))]]));
    return { live, total };
  }

  // own is what of the lead stands below: its command line, its files or a page.
  update(x, lead, own) {
    const slim = narrow(), crew = crewOf(x), helpers = crew.map((c) => c.y);
    for (const y of helpers) talkOf(helperOf(y)).track(y);
    const all = this.rounds(x, lead, crew), now = all.findLast((r) => r.team) || all.at(-1);
    const mine = now.rows.slice(1).map((z) => z.y), chosen = helpers.find((y) => y.id === view.sel);
    if (chosen) { clearTimeout(this.timer); this.over = 0; } // and stays until the user says so
    const auto = chosen || own ? null : this.follow(now.rows.slice(1)), y = own ? null : chosen || mine.find((z) => z.id === auto);
    this.shows = own === 'cli' ? x.id : y?.id || null;
    const used = (r) => { const n = tokensOf(r.rows.flatMap((z) => z.spans.map((s) => s.z))); return n ? h('button', { type: 'button', className: 'used1', title: tokenHint(n), onclick: () => tokenView(x.workspaceId) }, spent(n)) : ''; };
    const { live, total } = this.draw(this.now, now, x);
    const part = view.part, tab = (id, ...label) => h('span', { className: 'tab' + (part === id ? ' on' : '') }, h('button', { type: 'button', className: 'f', role: 'tab', 'aria-selected': String(part === id), onclick: () => { view.part = id; render(); } }, label));
    paint(this.title, slim ? toChat() : '', tab('flow', t('流程', 'Flow')), tab('diff', repoOf(wsOf(lead.ws))?.folder || repoOf(wsOf(lead.ws))?.scratch ? t('文件', 'Files') : t('仓库', 'Files'), lead.files.length ? h('span', { className: 'dim' }, lead.files.length) : ''), part === 'prev' || lead.pages(x) ? tab('prev', t('浏览器', 'Browser')) : '', h('span', { className: 'g1' }),
      part === 'flow' ? h('span', { className: 'tt1' }, live ? timer(new Date(now.from).toISOString()) : h('span', {}, span(total * 1000)), used(now)) : '', slim ? '' : button('x', t('收起', 'Close'), () => setPanel('')));
    // The conversation is out of sight here, and with it what is asked there.
    const asks = slim && [x, ...helpers].find((y) => look(y) === 'blocked');
    paint(this.wait, asks ? h('button', { type: 'button', onclick: () => setPanel('') }, mark('blocked'), h('span', { className: 'el g1' }, asks === x ? '' : roleName(asks) + ' ', stateText(asks)), t('去处理', 'Answer')) : '');
    this.lanes.hidden = part !== 'flow';
    this.lanes.classList.toggle('fold1', view.fold && !!this.shows);
    const before = all.filter((r) => r !== now && r.team).reverse();
    keep(this.past, before.map((r) => [r.from, {}, (node) => {
      const el = node || h('div', {}, h('button', { type: 'button', className: 'rh2', onclick: () => { if (!this.open.delete(r.from)) this.open.add(r.from); render(); } }), fold(false, h('div', { className: 'plane' })));
      const [head, body] = el.children, on = this.open.has(r.from);
      paint(head, icon('chev', 'turnc'), h('span', { className: 'el g1' }, plain(r.ask)), h('span', { className: 'crew' }, r.rows.slice(1).map((z) => agentIcon(z.y.agent))), h('span', { className: 'num' }, span(Math.max(0, r.to - r.from))));
      head.setAttribute('aria-expanded', String(on));
      if (on) this.draw(body.firstChild.firstChild, r, x);
      setFold(body, on);
      return el;
    }]));
    if (own) return put(this.low, [lead.panel]);
    const talk = y && talkOf(helperOf(y));
    if (talk) { put(this.low, [talk]); talk.update(helperOf(y), { face: view.inner || 'chat', crew: true }); } else {
      const going = ['working', 'blocked'].includes(look(x)), key = lang + going;
      if (this.low.firstChild?.dataset?.none !== key) this.low.replaceChildren(h('div', { className: 'nocrew', 'data-none': key }, going ? t('分好工后，帮手会出现在这里。', 'Helpers come up here once the work is divided.') : t('这次没有用帮手。', 'No helpers this time.'),
        h('button', { type: 'button', className: 'link1', onclick: () => setPanel('cli') }, t('看负责人的命令行', 'See the command line of the lead'))));
    }
  }
}

// put shows talks in a place. Leaving the page would reset how far they were
// scrolled.
function put(place, list, first) {
  const want = [...(first ? [first] : []), ...list.map((x) => x.el || x)];
  if (want.length === place.children.length && want.every((el, i) => place.children[i] === el)) return;
  for (const x of talks.values()) if (x.el.isConnected) x.at = x.scroll.scrollTop;
  place.replaceChildren(...want);
  for (const x of list) if (x.follow) { if (x.follow.on) x.follow.jump(); else x.scroll.scrollTop = x.at || 0; }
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

const toChat = () => h('button', { type: 'button', className: 'f back1', onclick: () => setPanel('') }, icon('back'), t('对话', 'Chat'));

function showFile() {
  if (sideBySide()) { view.face = 'prev'; render(); } else setPanel('prev'); // of a team, this is the side of the lead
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
  const now = members().filter(shown), one = now.length === 1, crew = one && crewed(task), w = task.list[0];
  const talksNow = now.map(talkOf);
  if (crew) renderCrew(now[0], talksNow[0]);
  else { put(panesRow, talksNow); now.forEach((m, i) => talksNow[i].update(m, { alone: one, face: one ? '' : view.face })); }
  const tab = (id, label) => h('button', { type: 'button', role: 'tab', 'aria-selected': String(view.face === id), onclick: () => { view.face = id; render(); } }, label);
  const open = one && panelOn();
  paint(head, h('h1', { className: 'el', title: task.name, 'data-id': task.id }, task.name),
    reposOf(task).slice(0, 2).map((repo) => h('button', { type: 'button', className: 'repo1', title: [repo.path, w.main ? t('直接在原文件夹里工作', 'Works in the folder itself') : t('在它的副本里工作', 'Works on a copy of it')].join('\n'), oncontextmenu: (e) => folderMenu(e, repo), onclick: () => (one ? setPanel('diff') : (view.face = 'diff', render())) }, repoIcon(repo), h('span', { className: 'el' }, placeOf(repo)))), reposOf(task).length > 2 ? h('span', { className: 'dim', title: reposOf(task).slice(2).map(placeOf).join('\n') }, '+' + (reposOf(task).length - 2)) : '',
    h('span', { className: 'g1' }),
    one ? '' : h('div', { className: 'seg', role: 'tablist', 'aria-label': t('看什么', 'Show') }, tab('chat', t('对话', 'Chat')), tab('cli', 'CLI'), tab('prev', t('浏览器', 'Browser')), tab('diff', t('仓库', 'Files'))),
    one && view.solo ? button('small', t('恢复并排', 'Side by side'), () => { view.solo = null; render(); }) : '',
    w.main ? '' : button('more', t('更多', 'More'), (e) => taskMenu(e, task)),
    one ? button('panel', open ? t('收起右侧', 'Close the panel') : t('打开右侧：流程、仓库、命令行', 'Open the panel: flow, files, command line'), () => setPanel(open ? '' : crew ? view.part : localStorage.lastPanel || 'diff'), { 'aria-pressed': String(open) }) : '');
}
const narrow = () => panesRow.clientWidth < 820;
// renderCrew shows a team: its lead on the left, and on the right who works
// when, above the conversation of one helper. Where there is no room, one of
// them at a time.
function renderCrew(m, lead) {
  const { x } = m, { flow } = lead, small = narrow(), open = panelOn();
  if (!crewOf(x).some(({ y }) => y.id === view.sel) && view.sel !== x.id) view.sel = null;
  const own = !open ? '' : view.part !== 'flow' ? view.part : view.sel === x.id || !crewOf(x).length && (!READABLE.includes(x.agent) || look(x) === 'error' || look(x) === 'blocked' && !x.menu && x.status.kind !== 'plan') ? 'cli' : '';
  lead.update(m, { face: 'chat', crew: true, beside: own });
  put(panesRow, [...(small && open ? [] : [lead]), ...(open ? [flow.el] : [])]);
  flow.shows = null;
  if (open) flow.update(x, lead, own); else for (const { y } of crewOf(x)) talkOf(helperOf(y)).track(y);
}
function talkOf(m) {
  if (!talks.has(m.key)) talks.set(m.key, new Talk(m));
  const talk = talks.get(m.key);
  talk.x = m.x;
  return talk;
}

// ---------- repositories that are not on this computer yet ----------

// account is the one on GitHub with its repositories, as far as this page has asked.
let account = { on: false }, accountAt = 0;
async function askAccount(fresh) {
  if (!fresh && (!state.github || Date.now() - accountAt < 300000)) return;
  accountAt = Date.now();
  try { account = await api('GET', '/github' + (fresh ? '?fresh' : '')); } catch (e) { account = { ...account, error: { code: e.code || 'offline' } }; }
  render();
}
const hereAs = (name) => state.repos.find((r) => { const s = state.sync?.[r.id]; return s?.name?.toLowerCase() === name.toLowerCase(); });
// away lists what the account has and this computer does not.
const away = () => (state.github ? account.repos || [] : []).filter((x) => !hereAs(x.name) && !state.repos.some((r) => r.id === x.repoId));
const isAddress = (s) => /^(https?:\/\/|ssh:\/\/|git@|(www\.)?github\.com\/)[^\s/]+[/:]?\S*\/\S+$/i.test(s) || /^[a-z\d][a-z\d-]*\/[\w.-]+$/i.test(s);

// getRepo downloads a repository, or finds it on this computer.
async function getRepo(from, more = {}) {
  let out;
  try { out = await api('POST', '/clone', { from, ...more }); } catch (e) {
    if (e.code !== 'empty' || !await beginIt()) throw e;
    out = await api('POST', '/clone', { from, ...more, begin: true });
  }
  state = await api('GET', '/state');
  if (out.repo) toast(t(`电脑上已经有它了，直接用 ${out.repo.path}`, `It is on this computer already: ${out.repo.path}`));
  render();
  return out;
}
const beginIt = () => sure(t('这个仓库还是空的', 'This repository is empty'), t('Tengen 要先放一个空的提交，才能从它开始工作。里面的文件不会变。', 'Tengen needs a first commit to begin from. It will make an empty one. Files in there stay as they are.'), t('放一个，并添加', 'Make it and add'));

// getLine shows how far a download is, or what stands in its way.
function getLine(d) {
  const drop = (label) => button('x', label, (e) => act(e.currentTarget, () => api('DELETE', '/clone/' + d.id)));
  if (!d.error) return h('p', { className: 'also1 get1', 'data-get': d.name, style: `--at:${d.percent}%` }, icon('down'), h('span', { className: 'el g1' }, t('正在下载 ', 'Downloading '), h('b', {}, d.name)), h('span', { className: 'dim num' }, d.percent || d.size ? [d.percent + '%', d.size].filter(Boolean).join(' · ') : t('正在连接…', 'Connecting…')), drop(t('取消下载', 'Cancel the download')));
  const again = (label, from, more) => h('button', { type: 'button', className: 'btn', onclick: (e) => act(e.currentTarget, async () => { const out = await getRepo(from, more); start.follow(d.id, out); render(); }) }, label);
  const code = d.error.code, short = d.from.startsWith('http') ? '' : d.from.match(/github\.com[:/](.+?)(\.git)?$/)?.[1];
  const what = code === 'login' ? t(`${d.name} 是私有仓库，或者不存在。登录后才能下载。`, `${d.name} is private, or does not exist. Sign in to download it.`) : code === 'missing' ? t(`找不到 ${d.name}。可能名字写错了，或登录的账号没有权限看它。`, `${d.name} was not found. Check its name, and whether your account may see it.`)
    : code === 'nologin' ? t(`${d.name} 是私有仓库，或者不存在。私有的要登录才能下载，但这台电脑的 Git 打不开登录窗口：安装 Git for Windows（git-scm.com）后重开 Tengen 再试。`, `${d.name} is private, or does not exist. A private one needs you to sign in, but Git on this computer cannot open a window for that. Install Git for Windows (git-scm.com) and start Tengen again.`)
    : code === 'key' && short ? t(`下载 ${d.name} 要用 SSH 密钥，但密钥没有通过。`, `${d.name} needs an SSH key, which was not accepted.`) : code === 'empty' ? t(`${d.name} 下载好了，但里面还是空的。`, `${d.name} is here, but it is empty.`) : t(`${d.name} 没有下载成功。`, `${d.name} was not downloaded.`) + syncWords(d.error);
  return h('p', { className: 'also1 get1 bad', 'data-get': d.name, title: d.error.detail || '' }, icon('warn'), h('span', { className: 'g1' }, what),
    code === 'login' ? again(t('登录并下载', 'Sign in and download'), d.from, { ask: true }) : code === 'key' && short ? again(t('改用网页登录', 'Sign in with the browser'), short, { ask: true })
      : code === 'empty' ? h('button', { type: 'button', className: 'btn', onclick: (e) => act(e.currentTarget, async () => { if (!await beginIt()) return; const r = await api('POST', '/repos', { path: d.path, begin: true }); for (const w of d.for || []) await api('POST', `/workspaces/${w}/repos`, { repoId: r.id }); state = await api('GET', '/state'); start.follow(d.id, { repo: r }); await api('DELETE', '/clone/' + d.id); render(); }) }, t('用它开始', 'Begin with it'))
        : code === 'nologin' ? '' : again(t('重试', 'Try again'), d.from), drop(t('不要了', 'Never mind')));
}
const taken = new Set(); // downloads that this page has dealt with
function arrived() {
  for (const d of state.downloads || []) {
    if (!d.repoId || d.error || taken.has(d.id)) continue;
    taken.add(d.id);
    const mine = start.now?.gets.find((g) => g.id === d.id);
    if (mine) mine.repoId = d.repoId;
    if (!mine || view.page !== 'new') toast(d.for?.length ? t(`${d.name} 已下载并加入，下一条消息起 AI 就能改它`, `${d.name} is here. The agent can change it from the next message on`) : t(`${d.name} 下载好了`, `${d.name} is here`));
    api('DELETE', '/clone/' + d.id).catch(() => {});
  }
}

// connectAccount lets the user sign in to GitHub, with the window of git.
function connectAccount(then, other) {
  let stop, ok = false;
  const say = h('p', { role: 'status' });
  const d = dialog(other ? t('换一个 GitHub 账号', 'Use another GitHub account') : t('连接 GitHub', 'Connect GitHub'), [
    h('p', {}, other ? t(`Git 会先忘掉 ${state.github} 的登录，再打开登录窗口。之后更新和上传也用新账号。`, `Git forgets ${state.github} and opens a window to sign in. Updates and uploads use the new account as well.`) : t('连接后，可以直接从你账号的仓库里选。如果 Git 已经登录过，不会再问；没有的话，会打开登录窗口。', 'You can then choose from the repositories of your account. If Git knows you already, it does not ask. Otherwise a window comes up.')),
    h('ul', { className: 'notes' }, [other ? t('浏览器里还登录着原来的账号时，请先在 github.com 上退出它。', 'If your browser is still signed in with the old account, sign out on github.com first.') : t('公开的仓库不用连接，粘贴链接就能下载。', 'Public repositories need no account. Paste the link.'), t('Tengen 看不到也不保存你的密码，登录由 Git 自己保管。', 'Tengen neither sees nor keeps your password. Git takes care of the sign-in.'), t('AI 不能上传，上传只有你能点。', 'Agents cannot upload. Only you can.')].map((x) => h('li', {}, x))), say,
  ], other ? t('忘掉并重新登录', 'Forget and sign in') : t('连接', 'Connect'), async (b) => {
    b.disabled = true;
    stop = new AbortController();
    say.className = 'dim';
    say.textContent = t('请在弹出的窗口或浏览器里完成登录，这里会自己继续…', 'Sign in with the window or the browser that comes up. This goes on by itself…');
    try {
      account = await api('POST', '/github', { other: !!other }, stop.signal);
      accountAt = Date.now();
      return ok = true;
    } catch (e) {
      say.className = 'amb';
      say.textContent = e.code === 'login' ? t('没有完成登录。可以再试一次。', 'You are not signed in yet. You can try again.') : e.code === 'nologin' ? t('这台电脑的 Git 不能打开登录窗口。安装 Git for Windows（git-scm.com）后重开 Tengen 再试。', 'Git on this computer cannot open a window to sign in. Install Git for Windows (git-scm.com) and start Tengen again.') : e.code ? syncWords(e) : e.message;
    } finally { b.disabled = false; }
  }, 'narrow');
  d.addEventListener('close', async () => {
    stop?.abort();
    state = await api('GET', '/state').catch(() => state);
    render();
    if (ok) { toast(t(`已连接 ${account.login}`, `Connected as ${account.login}`)); then?.(); }
  });
}

// pickRepo offers the repositories on this computer, those of the account on
// GitHub, and whatever address somebody pastes.
function pickRepo(anchor, o) {
  const input = h('input', { type: 'text', spellcheck: false, autocomplete: 'off', placeholder: t('查找，或粘贴 GitHub 链接', 'Find, or paste a link from GitHub'), 'aria-label': t('查找仓库，或粘贴链接', 'Find a repository, or paste a link') });
  const list = h('div', { className: 'opts', role: 'listbox' });
  let items = [], at = 0, key = '';
  const mark = () => { items.forEach((el, i) => el.setAttribute('aria-selected', String(i === at))); items[at]?.scrollIntoView({ block: 'nearest' }); };
  const fill = () => {
    const q = input.value.trim(), low = q.toLowerCase(), hit = (...names) => !q || names.some((n) => n?.toLowerCase().includes(low));
    items = [];
    const row = (ic, label, run, side, title) => { const el = h('button', { type: 'button', role: 'option', title: title || '', onclick: () => { menu.hidePopover(); run(); } }, typeof ic === 'string' ? icon(ic) : ic, h('span', { className: 'g1 el' }, label), side ? h('span', { className: 'dim' }, side) : ''); items.push(el); return el; };
    const name = (full) => { const i = full.indexOf('/') + 1; return [h('span', { className: 'dim' }, full.slice(0, i)), full.slice(i)]; };
    const get = (from) => act(null, () => o.get(from));
    const local = o.here === false ? [] : state.repos.filter((r) => !r.scratch && !o.skip?.includes(r.id) && hit(placeOf(r), r.name, state.sync?.[r.id]?.name));
    const all = away(), far = all.filter((x) => hit(x.name, x.about)), most = 60;
    const exact = far.some((x) => x.name.toLowerCase() === low) || local.some((r) => state.sync?.[r.id]?.name?.toLowerCase() === low);
    const link = q && isAddress(q) && !exact && row('down', [t('下载 ', 'Download '), h('b', {}, q.replace(/^(https?:\/\/)?(www\.)?github\.com\/([^/]+\/[^/?#]+).*$/i, '$3').replace(/\.git$/, ''))], () => get(q));
    const out = [link || '', o.none && hit(t('不用文件夹', 'No folder')) ? row('chat', t('不用文件夹，只是聊聊', 'No folder, just talk'), o.none) : ''];
    if (local.length) out.push(h('div', { className: 'og' }, t('在这台电脑上', 'On this computer')), local.map((r) => row(repoIcon(r), placeOf(r), () => o.pick(r), '', r.path)));
    if (state.github) {
      out.push(far.length || !q || account.error ? h('div', { className: 'og' }, t('在 GitHub 上', 'On GitHub'), h('span', { className: 'dim' }, state.github)) : '',
        far.slice(0, most).map((x) => row('down', name(x.name), () => get(x.name), x.archived ? t('已归档', 'Archived') : x.private ? t('私有', 'Private') : '', x.about)),
        account.error ? h('p', { className: 'amb' }, account.error.code === 'login' ? [t('登录已经失效。', 'The sign-in does not work any more. '), h('button', { type: 'button', className: 'link1', onclick: () => { menu.hidePopover(); connectAccount(o.again); } }, t('重新登录', 'Sign in again'))] : syncWords(account.error)) : '',
        !account.repos && !account.error ? h('p', { className: 'dim' }, t('正在读取…', 'Reading…')) : far.length > most ? h('p', { className: 'dim' }, t(`还有 ${far.length - most} 个，输入名字来找。`, `${far.length - most} more. Type a name to find one.`)) : !q && !all.length && !account.error ? h('p', { className: 'dim' }, t('账号里的仓库都已经在电脑上了。', 'All of them are on this computer.')) : '');
    }
    if (link || far.length) out.push(h('p', { className: 'dim to1' }, icon('fold'), h('span', { className: 'el g1', title: state.downloadTo }, t('下载到 ', 'Downloads go to '), state.downloadTo), h('button', { type: 'button', className: 'link1', onclick: () => { menu.hidePopover(); whereTo(o.again); } }, t('更改', 'Change'))));
    if (q && !items.length) out.push(h('p', { className: 'dim' }, t('没有找到。可以粘贴链接，或写成“主人/仓库名”。', 'Nothing found. Paste a link, or write owner/name.')));
    out.push(h('hr'), state.github ? '' : row('github', t('连接 GitHub，从你的仓库里选…', 'Connect GitHub to choose from yours…'), () => connectAccount(o.again)), row('fold', t('添加文件夹…', 'Add a folder…'), o.folder));
    list.replaceChildren(...h('div', {}, out).childNodes);
    at = Math.min(at, items.length - 1);
    mark();
  };
  input.oninput = () => { at = 0; fill(); };
  input.onkeydown = (e) => {
    if (e.isComposing) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); at = (at + (e.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length; mark(); }
    if (e.key === 'Enter') { e.preventDefault(); items[at]?.click(); }
  };
  const menu = popup(anchor, 'models repop', input, list);
  menu.redraw = () => { const now = JSON.stringify([state.github, state.downloadTo, state.repos.length, account.at, account.error, account.repos?.length]); if (now !== key) { key = now; const top = list.scrollTop; fill(); list.scrollTop = top; } };
  menu.redraw();
  input.focus();
  askAccount();
  return menu;
}

// ---------- a new conversation ----------

const SCRATCH = 'scratch';
const start = {
  box: new Box(() => start.run(), 3),
  // An @ in the text says who does it, or who does which part.
  people: (word) => byModel(usable(), word, '').map((p) => ({ ...p, hint: p.hint || (p.model ? '' : t('写明由它做哪部分', 'Say which part it does')) })),
  // asked is how the task will be started, with what the text says about it.
  asked() {
    const n = this.now, named = mentioned(this.box.value, this.people('*')).map(({ agent, model, as }) => ({ agent, model, as }));
    // The name of an agent alone means the model that was chosen for it here.
    const chosen = n.way === 'each' ? n.each : n.way === 'one' && named.length === 1 ? [n.one] : n.way === 'one' ? [...n.team, n.one] : n.team;
    const who = named.map((m) => (m.model ? m : { ...m, model: n.at[m.agent] ?? chosen.find((c) => c.agent === m.agent)?.model ?? '' }));
    if (!who.length) return { ...n, who };
    if (n.way === 'each') return { ...n, each: who.slice(0, 8), who };
    if (n.way === 'one' && who.length === 1) return { ...n, one: who[0], who };
    const can = usable().filter((a) => a.canLead), able = who.filter((m) => can.some((a) => a.id === m.agent)).slice(0, 6);
    const lead = n.way === 'team' ? n.lead : can.some((a) => a.id === n.one.agent) ? n.one : n.lead;
    return { ...n, way: 'team', lead, team: able, who };
  },
  // choose sets the model of one who is named in the text.
  choose(m, model) {
    const a = state.agents.find((x) => x.id === m.agent), own = this.people('*').filter((p) => p.agent === m.agent);
    // Where the text names a model, the new one takes its place there.
    if (own.some((p) => p.model && handle(p).toLowerCase() === m.as.toLowerCase() || p.model && p.label.toLowerCase() === m.as.toLowerCase())) {
      const next = own.find((p) => p.model === model) || own.find((p) => !p.model);
      this.box.value = this.box.text.value.replace(new RegExp(`([@＠])${literal(m.as)}`), (_, at) => at + handle(next));
      if (next.model) return render();
    }
    this.now.at[a.id] = model;
    render();
  },
  bar: h('div', { className: 'bar1' }),
  extra: h('div', { className: 'more' }),
  news: h('div', { className: 'news1' }),
  not: new Set(), // repositories that the text names, but that are not meant
  // take puts a repository into the next conversation: as the first one if there
  // was none, or if the user has not chosen another one meanwhile.
  take(id, main, was) {
    const n = this.now;
    if (main && (n.repo === was || n.repo === SCRATCH)) n.repo = id; else if (id !== n.repo && !n.more.includes(id)) n.more.push(id);
    localStorage.start = JSON.stringify(n);
  },
  // get does the same with one that has to be downloaded first.
  async get(from, main) {
    const out = await getRepo(from), was = this.now.repo;
    if (out.repo) this.take(out.repo.id, main, was); else if (!this.now.gets.some((g) => g.id === out.download.id)) this.now.gets.push({ id: out.download.id, name: out.download.name, main, was });
    localStorage.start = JSON.stringify(this.now);
    render();
  },
  // follow goes on when a download was tried again.
  follow(id, out) {
    for (const g of this.now?.gets || []) if (g.id === id) { if (out.repo) g.repoId = out.repo.id; else g.id = out.download.id; }
  },
  ways: h('div', { className: 'ways', role: 'radiogroup' }),
  load() {
    const old = JSON.parse(localStorage.start || '{}'), can = usable();
    const known = (m) => m && can.some((a) => a.id === m.agent);
    const first = { agent: (can.find((a) => a.installed) || can[0])?.id, model: '' };
    this.now = {
      at: {}, more: [], gets: old.gets || [], repo: old.repo, way: old.way || 'one', one: known(old.one) ? old.one : first,
      each: (old.each || []).filter(known), lead: known(old.lead) ? old.lead : first, team: (old.team || []).filter(known),
      plan: old.plan !== false, decides: old.decides !== false, auto: old.auto !== false, deep: old.deep === true, planning: !!old.planning, subagents: old.subagents !== false, delegate: old.delegate !== false,
    };
    const other = can.filter((a) => a.canLead).sort((a, b) => b.installed - a.installed).map((a) => ({ agent: a.id, model: '' }));
    if (!this.now.each.length) this.now.each = other.slice(0, 2);
    if (!this.now.team.length) this.now.team = other.filter((m) => m.agent !== this.now.lead.agent).filter((m, i) => !i || can.find((a) => a.id === m.agent).installed);
  },
  draw() {
    if (!this.now) this.load();
    const n = this.now, repos = state.repos.filter((r) => !r.scratch), eff = this.asked(), named = eff.who.length;
    n.gets = n.gets.filter((g) => {
      const d = state.downloads?.find((x) => x.id === g.id), r = repos.find((x) => x.id === g.repoId) || !d && hereAs(g.name);
      if (r) this.take(r.id, g.main, g.was);
      return !r && (d || g.repoId);
    });
    if (n.repo !== SCRATCH && !repos.some((r) => r.id === n.repo)) n.repo = repos[0]?.id || SCRATCH;
    const repo = repos.find((r) => r.id === n.repo);
    n.more = repo ? n.more.filter((id) => id !== n.repo && repos.some((r) => r.id === id)) : [];
    const coming = n.gets.find((g) => g.main && (g.was === n.repo || n.repo === SCRATCH));
    const set = (f) => { f(); localStorage.start = JSON.stringify(n); render(); };
    const ways = { one: [t('一个 AI', 'One AI'), t('直接对话，由它完成', 'Talk to it, it does the work')], many: [t('各做一份', 'Each on its own'), t('几个 AI 做同一件事，由你比较', 'Several do the same, you compare')], team: [t('团队协作', 'A team'), t('一个负责，分工给其他几个', 'One leads and hands out the work')] };
    this.ways.setAttribute('aria-label', t('怎么做', 'How'));
    paint(this.ways, Object.entries(ways).map(([id, [name, hint]]) => { const way = id === 'many' ? 'each' : id; return h('button', { type: 'button', role: 'radio', title: hint, 'aria-checked': String(eff.way === way), onclick: () => set(() => { n.way = way; }) }, icon(id), h('span', {}, name)); }));
    const model = (m, agents, put, label) => pill(modelName(m.agent, m.model), (e) => pickModel(e.currentTarget, m, agents, (agent, name) => set(() => put({ agent, model: name }))), label);
    const crew = usable().filter((a) => a.canLead);
    this.box.ghost.place(t('描述你想要的结果，Enter 开始', 'Describe the result you want, Enter to start'));
    this.box.people = this.people;
    this.box.inline = true;
    this.box.changed = () => { const key = JSON.stringify([this.asked().who, namedRepos(this.box.value).map((r) => r.id), namedAway(this.box.value)]); if (key !== this.key) { this.key = key; render(); } };
    this.box.text.setAttribute('aria-label', t('要做什么', 'What should be done'));
    this.box.tools([
      h('button', { type: 'button', className: 'pill', title: repo ? repo.path + '\n' + t('在副本里工作，点“采用”之前，原来的文件不会变。', 'Works on a copy. Your files stay as they are until you apply a result.') : t('不碰你的任何文件夹。做出来的文件可以在对话里下载。', 'Touches none of your folders. Files it makes can be downloaded from the conversation.'), onclick: (e) => this.pickMain(e.currentTarget) }, coming ? icon('down') : repo ? repoIcon(repo) : icon('chat'), h('span', { className: 'el' }, coming ? coming.name.split('/').pop() : repo ? placeOf(repo) : t('不用文件夹', 'No folder')), icon('pick')),
      n.more.map((id) => { const r = repos.find((y) => y.id === id); return h('span', { className: 'mem rm1', title: r.path }, h('span', {}, repoIcon(r), h('span', { className: 'el' }, placeOf(r))), button('x', t(`不带 ${placeOf(r)}`, `Without ${placeOf(r)}`), () => set(() => { n.more = n.more.filter((y) => y !== id); }))); }),
      repo ? h('button', { type: 'button', className: 'pill', title: t('这个对话还要改别的仓库', 'This is about another repository too'), 'aria-label': t('再加一个仓库', 'Add a repository'), onclick: (e) => this.pickMore(e.currentTarget) }, icon('plus'), n.more.length ? '' : h('span', { className: 'el' }, t('仓库', 'Repository'))) : ''],
    [eff.way === 'one' ? (named ? model(eff.one, usable().filter((a) => a.id === eff.one.agent), (m) => this.choose(eff.who[0], m.model), t('型号', 'Model')) : model(n.one, usable(), (m) => { n.one = m; n.at = {}; }, t('型号', 'Model'))) : eff.way === 'team' ? [h('span', { className: 'dim wayl' }, t('负责人', 'Lead')), model(eff.lead, crew, (m) => { if (n.way === 'one') n.one = m; else n.lead = m; }, t('负责人', 'Lead'))] : '',
      h('button', { className: 'go p', title: t('开始', 'Start'), 'aria-label': t('开始', 'Start') }, icon('send'))]);
    // Who works on it, each in a word. A click changes one; what it has used of
    // its plan stands in the hint, and below only when little is left.
    const short = (m) => (m.model ? modelLabel(m.agent, m.model) : agentName(m.agent));
    const usual = (m) => (!m.model && usualModel(m.agent) ? h('span', { className: 'dim el' }, usualModel(m.agent)) : '');
    const about = (m) => [modelName(m.agent, m.model), usable().find((a) => a.id === m.agent)?.installed ? roomText(m.agent) : t('首次使用时自动安装', 'Installed on first use')].filter(Boolean).join(' · ');
    const from = eff.way === 'team' ? crew : usable(), list = eff.way === 'team' ? n.team : n.each, most = eff.way === 'team' ? 4 : 8;
    const who = named ? (eff.way === 'team' ? eff.team : eff.each).map((m) => h('span', { className: 'mem' }, h('button', { type: 'button', className: 'el', title: about(m), onclick: (e) => pickModel(e.currentTarget, m, from.filter((a) => a.id === m.agent), (_, name) => this.choose(m, name)) }, agentIcon(m.agent), h('span', { className: 'el' }, short(m)), usual(m))))
      : [list.map((m, i) => h('span', { className: 'mem' }, h('button', { type: 'button', className: 'el', title: about(m), onclick: (e) => pickModel(e.currentTarget, m, from, (agent, name) => set(() => { list[i] = { agent, model: name }; n.at = {}; })) }, agentIcon(m.agent), h('span', { className: 'el' }, short(m)), usual(m)),
        list.length > 1 ? button('x', t(`去掉 ${short(m)}`, `Remove ${short(m)}`), () => set(() => list.splice(i, 1))) : '')),
      list.length < most ? button('plus', t('再加一个', 'Add one'), () => set(() => { const rest = from.filter((a) => a.canLead && !list.some((m) => m.agent === a.id)); list.push({ agent: (rest[0] || from[0]).id, model: '' }); }), { className: 'ib add1' }) : ''];
    const spent = (eff.way === 'one' ? [eff.one] : eff.way === 'each' ? eff.each : [eff.lead, ...eff.team]).filter((m, i, l) => roomOf(m.agent)?.used >= 90 && l.findIndex((o) => o.agent === m.agent) === i);
    const plans = eff.way !== 'team' && (eff.way === 'one' ? [eff.one] : eff.each).every((m) => canPlan(m.agent));
    const tick = (key, label, hint) => h('label', { className: 'opt1' }, h('input', { type: 'checkbox', checked: n[key], onchange: (e) => set(() => { n[key] = e.target.checked; }) }), h('span', {}, label, h('span', { className: 'dim' }, hint)));
    const choices = () => (eff.way === 'team' ? [tick('plan', t('先看分工', 'Plan first'), t('同意后才开始', 'It starts when you approve')), tick('decides', t('负责人代为批准', 'The lead approves'), t('有风险的仍会问你', 'Risky ones still come to you')), tick('auto', t('按难度选型号', 'Models by difficulty'), t('没指定型号的帮手，由负责人来选', 'The lead chooses where you have named none')), tick('deep', t('帮手可以再找帮手', 'Helpers may have helpers'), t('最多 4 层', 'Up to 4 levels'))]
      : [plans ? tick('planning', t('先出计划', 'Plan first'), t('同意后才动手', 'It starts when you approve')) : '', tick('subagents', t('允许建立子代理', 'Allow subagents'), t('把大任务拆开并行做', 'To do parts of a large task at once')), tick('delegate', t('允许委托其他模型', 'Allow other models'), t('把合适的部分交给别家', 'To hand suitable parts to them'))]);
    paint(this.bar, this.ways, h('button', { type: 'button', className: 'pill opts1', onclick: (e) => popup(e.currentTarget, 'optm', h('div', { className: 'optl' }, choices())) }, plans && n.planning ? t('选项 · 先出计划', 'Options · plan first') : t('选项', 'Options'), icon('pick')));
    const with1 = repo ? [repo, ...n.more.map((id) => repos.find((r) => r.id === id))] : [];
    with1.forEach(lookAt);
    // A repository that the text names, but which is not chosen.
    const said = namedRepos(this.box.value).filter((r) => !with1.includes(r) && !this.not.has(r.id));
    const far = namedAway(this.box.value).filter((x) => !this.not.has(x) && !n.gets.some((g) => g.name.toLowerCase() === x.toLowerCase()));
    if (this.box.value) askAccount();
    paint(this.news, n.gets.map((g) => { const d = state.downloads?.find((x) => x.id === g.id); return d ? getLine(d) : ''; }),
      far.slice(0, 2).map((x) => h('p', { className: 'also1' }, h('span', { className: 'g1' }, t('电脑上还没有 ', 'Not on this computer yet: '), h('b', {}, x)), button('x', t('不用', 'No'), () => { this.not.add(x); render(); }), h('button', { type: 'button', className: 'btn', onclick: (e) => act(e.currentTarget, () => this.get(x, !repo)) }, icon('down'), repo ? t('下载并加入', 'Download and add') : t('下载并在那里做', 'Download and work there')))),
      said.slice(0, 2).map((r) => h('p', { className: 'also1' }, h('span', { className: 'g1' }, repo ? t('也要改 ', 'Change ') : t('要在 ', 'Work in '), h('b', {}, placeOf(r)), repo ? t(' 吗？', ' as well?') : t(' 里做吗？', '?')), button('x', t('不用', 'No'), () => { this.not.add(r.id); render(); }), h('button', { type: 'button', className: 'btn', onclick: () => set(() => { if (repo) n.more.push(r.id); else n.repo = r.id; }) }, repo ? t('加入', 'Add') : t('在那里做', 'Work there')))),
      with1.map((r) => syncLines(r, with1.length > 1)));
    paint(this.extra, eff.way === 'one' ? '' : h('div', { className: 'mems' }, h('span', { className: 'dim' }, named ? t('按你 @ 的分工', 'As you said with @') : eff.way === 'team' ? t('帮手', 'Helpers') : t('谁来做', 'Who')), who),
      spent.length ? h('p', { className: 'low1' }, spent.map((m) => { const u = roomOf(m.agent), when = u.resets ? inTime(u.resets) : ''; return h('span', {}, u.used >= 99.5 ? t(`${agentName(m.agent)} 的额度已用完${when ? '，' + when : ''}`, `The plan of ${agentName(m.agent)} is used up. ${when}`) : t(`${agentName(m.agent)} 的额度快用完了${when ? '，' + when : ''}`, `Little is left of the plan of ${agentName(m.agent)}. ${when}`)); })) : '');
  },
  pickMain(at) {
    const set = (id) => { this.now.repo = id; localStorage.start = JSON.stringify(this.now); render(); };
    pickRepo(at, { none: () => set(SCRATCH), pick: (r) => set(r.id), get: (from) => this.get(from, true), folder: () => repoDialog(), again: () => at.isConnected && this.pickMain(at) });
  },
  pickMore(at) {
    const add = (r) => { this.take(r.id); render(); };
    pickRepo(at, { skip: [this.now.repo, ...this.now.more], pick: add, get: (from) => this.get(from), folder: () => repoDialog(add), again: () => at.isConnected && this.pickMore(at) });
  },
  async run() {
    if (this.now.gets.length) return toast(t(`等 ${this.now.gets[0].name} 下载好再开始，或者先去掉它`, `Wait until ${this.now.gets[0].name} is here, or remove it first`), true);
    looked.delete(this.now.repo); // the next conversation should know again
    const n = this.asked(), alone = n.who.length === 1 && n.way !== 'team', words = alone ? this.box.value.replace(new RegExp(`[@＠]${literal(n.who[0].as)}[\\s，,：:]*`), '').trim() : this.box.value;
    if (!words) return toast(t('还没写要做什么', 'Say what should be done'), true);
    if (this.busy) return;
    this.busy = true;
    if (!host && notifyMode() !== 'off' && 'Notification' in window && Notification.permission === 'default') Notification.requestPermission();
    const made = await act(this.box.right.querySelector('.go'), () => api('POST', '/workspaces', { repoId: n.repo, more: n.more, prompt: words,
      ...(n.way === 'team' ? { lead: n.lead, team: n.team, planFirst: n.plan, decides: n.decides, autoModel: n.auto, levels: n.deep ? 4 : 1 } : { agents: (n.way === 'one' ? [n.one] : n.each).map((m) => ({ ...m, count: 1 })), subagents: n.subagents, delegate: n.delegate, planning: n.planning && (n.way === 'one' ? [n.one] : n.each).every((m) => canPlan(m.agent)) }) }));
    this.busy = false;
    if (!made) return;
    this.box.value = '';
    Object.assign(this.now, { at: {}, more: [] });
    this.not.clear();
    this.key = '';
    state = await api('GET', '/state');
    view.face = 'chat';
    openTask(made[0].taskId);
  },
};
// namedRepos finds the repositories that a text names, with the owner or alone.
function namedRepos(text) {
  const low = text.toLowerCase(), has = (name) => name.length > 2 && new RegExp(`(^|[^\\w./-])${literal(name.toLowerCase())}(?![\\w-])`).test(low);
  return (state?.repos || []).filter((r) => { if (r.scratch) return false; const s = state.sync?.[r.id]; return s?.page && has(s.name) || has(placeOf(r)) || has(r.name); });
}
// namedAway finds those that are not here: links to GitHub, and what the account
// has. A name alone has to look like one, as many are common words.
function namedAway(text) {
  const out = [], low = text.toLowerCase(), add = (name) => { if (!hereAs(name) && !out.some((x) => x.toLowerCase() === name.toLowerCase())) out.push(name); };
  for (const m of text.matchAll(/(?:https?:\/\/(?:www\.)?github\.com\/|git@github\.com:)([a-z\d][a-z\d-]*\/[\w.-]*\w)/gi)) if (!/^(features|topics|orgs|settings|marketplace|sponsors|users|search|login|about|apps|collections)\//i.test(m[1])) add(m[1].replace(/\.git$/, ''));
  for (const { name } of away()) { const short = name.split('/')[1]; if ([name, /[-_.\d]/.test(short) && short.length > 3 ? short : ''].some((x) => x && low.includes(x.toLowerCase()) && new RegExp(`(^|[^\\w./-])${literal(x.toLowerCase())}(?![\\w-])`).test(low))) add(name); }
  return out;
}
function newIn(repo) { if (!start.now) start.load(); start.now.repo = repo; go('new'); }

// ---------- overview ----------

const filter = h('input', { type: 'text', oninput: () => render() });
function renderHome() {
  filter.placeholder = t('筛选', 'Filter');
  filter.setAttribute('aria-label', t('筛选', 'Filter'));
  if (head.firstChild?.dataset?.home !== lang) head.replaceChildren(h('h1', { 'data-home': lang }, t('总览', 'Overview')), h('span', { className: 'g1' }), filter, h('button', { type: 'button', className: 'btn p', onclick: () => go('new') }, t('新对话', 'New conversation')));
  const q = filter.value.trim().toLowerCase();
  const all = tasks().filter((x) => !x.list[0]?.archived).map((x) => ({ ...x, terms: taskTerms(x).filter((y) => y.agent !== 'shell') })).filter((x) => x.terms.length && (!q || `${x.name} ${x.repo?.name} ${placeOf(x.repo)} ${agentNames(x)}`.toLowerCase().includes(q)));
  const group = (label, states) => {
    const list = all.filter((x) => states.includes(overall(x.terms))).sort((a, b) => ms(b.at) - ms(a.at));
    if (!list.length) return '';
    return h('section', {}, h('h2', { className: 'gh' }, label, h('span', { className: 'dim' }, list.length)), list.map((x) => {
      const s = overall(x.terms), lead = x.terms.findLast((y) => look(y) === s && !y.parent) || x.terms.find((y) => look(y) === s), kept = x.list.some((w) => w.accepted) && s === 'done';
      return h('button', { type: 'button', className: 'tr ' + s, 'data-id': x.id, oncontextmenu: (e) => taskMenu(e, x), onclick: () => openTask(x.id), onkeydown: (e) => { const d = { ArrowDown: 1, ArrowUp: -1 }[e.key]; if (d) { e.preventDefault(); const l = [...board.querySelectorAll('.tr')]; l[l.indexOf(e.currentTarget) + d]?.focus(); } } },
        mark(kept ? 'kept' : s, stateText(lead)),
        h('span', { className: 't1' }, h('b', { className: 'el' }, x.name), h('span', { className: 'el ' + (s === 'blocked' ? 'amb' : s === 'error' ? 'red' : 'dim') }, s === 'blocked' ? `${agentName(lead.agent)} ${saidBy(lead) || stateText(lead)}` : s === 'error' ? saidBy(lead) || stateText(lead) : s === 'working' ? lead.status.msg : lead.answer)),
        h('span', { className: 'ags dim' }, [...new Set([...x.terms, ...x.copies.flatMap((w) => termsOf(w.id))].filter((y) => y.agent !== 'shell').map((y) => y.agent))].map((a) => agentIcon(a)), h('span', { className: 'el' }, agentNames(x))), h('span', { className: 'fo dim el' }, x.repo?.scratch ? '' : placeOf(x.repo)), h('span', { className: 'dim el at' }, s === 'working' ? timer(began(lead)) : when(x.at)));
    }));
  };
  paint(board, all.length ? [group(t('等你处理', 'Waiting for you'), ['blocked']), group(t('出错', 'Failed'), ['error']), group(t('正在工作', 'At work'), ['working']), group(t('已完成', 'Done'), ['done', 'idle']), group(t('已停止', 'Stopped'), ['stopped'])]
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
  load() { const ws = wsOf(this.ws)?.with || this.ws; return talks.get(ws)?.load() || [...talks.values()].find((x) => x.ws === ws)?.load(); }
  // Rebuilding the page would drop half-typed text, so only do it when what it shows changed.
  sync() {
    const notes = state.notes.filter((n) => n.workspaceId === this.ws);
    const targets = termsOf(wsOf(this.ws)?.with || this.ws).filter((x) => x.running && x.agent !== 'shell');
    const key = JSON.stringify([notes, targets.map((x) => x.id), this.draft && this.draft.at, !!this.data, this.only, lang]);
    if (key === this.key) return;
    this.key = key;
    const top = this.el.scrollTop;
    this.el.classList.toggle('solo1', !!this.only); // its name stands above already
    this.el.replaceChildren(...this.build(notes, targets));
    this.el.scrollTop = top;
    this.el.querySelector('.note textarea')?.focus({ preventScroll: true });
  }
  build(notes, targets) {
    if (!this.data) return [h('div', { className: 'empty dim' }, t('正在读取改动…', 'Reading changes…'))];
    const d = this.data;
    const blocks = d.files.filter((f) => !this.only || f.path === this.only).map((f) => this.file(f, notes));
    const shown = new Set(blocks.flatMap((b) => b.noteIds));
    const lost = this.only ? [] : notes.filter((n) => !shown.has(n.id));
    return [notes.length ? this.sendBar(notes, targets) : '',
      lost.map((n) => this.note(n, `${n.file}:${n.line} `)),
      blocks.map((b) => b.el),
      d.files.length ? '' : h('p', { className: 'nil' }, t('还没有改动。', 'No changes yet.'))].flat().filter(Boolean);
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
}

// Repos shows the repositories of a conversation as folders, with what is
// different in them on top. A click shows one file, with a way back.
class Repos {
  constructor(ws) {
    this.ws = ws;
    this.find = h('input', { type: 'text', spellcheck: false, oninput: () => this.draw() });
    this.bar = h('div', { className: 'nav1' });
    this.list = h('div', { className: 'bd flist' });
    this.main = h('div', { className: 'face' }, this.bar, this.list);
    this.el = h('div', { className: 'face' }, this.main);
    this.parts = new Map(); // by workspace
  }
  part(ws) { if (!this.parts.has(ws)) { const f = new Files(ws, this); this.parts.set(ws, f); this.el.append(f.el); } return this.parts.get(ws); }
  set(ws, data) { this.part(ws).set(data); }
  // open is called with a file, with * for all changes, or with nothing for the list.
  open(path, ws = this.ws, text = true) { for (const f of this.parts.values()) f.path = null; Object.assign(this.part(ws), { path: path || null, text }); }
  get places() { const w = wsOf(this.ws); return !w ? [] : w.parent ? [w] : placesOf(w); }
  update(files) {
    const all = this.places;
    for (const [id, f] of this.parts) if (!all.some((w) => w.id === id)) { f.el.remove(); this.parts.delete(id); }
    for (const w of all) this.part(w.id).take(files.filter((f) => f.ws === w.id), files.stamp);
    this.draw();
  }
  draw() {
    const all = this.places, open = [...this.parts.values()].find((f) => f.path);
    this.main.hidden = !!open;
    for (const f of this.parts.values()) f.el.hidden = f !== open;
    if (open) return open.draw();
    const w = wsOf(this.ws), q = this.find.value.trim().toLowerCase();
    this.find.placeholder = t('筛选文件', 'Filter files'); this.find.setAttribute('aria-label', t('筛选文件', 'Filter files'));
    const can = w && !w.main && !w.parent;
    if (!this.find.parentNode) this.bar.replaceChildren(this.find, this.more = h('span', { className: 'navt' }));
    paint(this.more, can ? button('plus', t('让这个对话也能改别的仓库', 'Let this conversation change another repository too'), (e) => this.pick(e.currentTarget)) : '');
    const gets = (state.downloads || []).filter((d) => d.for?.includes(this.ws) && !(d.repoId && !d.error));
    const top = this.list.scrollTop, bodies = all.map((p) => this.part(p.id).rows(q, all.length > 1));
    paint(this.list, gets.map(getLine), bodies);
    this.list.scrollTop = top;
  }
  pick(at) {
    const add = (r) => act(null, () => api('POST', `/workspaces/${this.ws}/repos`, { repoId: r.id }), t(`已加入 ${placeOf(r)}，下一条消息起 AI 就能改它`, `Added ${placeOf(r)}. The agent can change it from the next message on`));
    pickRepo(at, { skip: this.places.map((p) => p.repoId), pick: add, get: (from) => getRepo(from, { for: this.ws }), folder: () => repoDialog(add), again: () => at.isConnected && this.pick(at) });
  }
}

class Files {
  constructor(ws, home) {
    this.ws = ws;
    this.home = home;
    this.changes = new Diff(ws);
    this.bar = h('div', { className: 'nav1' });
    this.body = h('div', { className: 'bd pvw' });
    this.el = h('div', { className: 'face', hidden: true }, this.bar, this.changes.el, this.body);
    this.dirs = new Set(); // that are unfolded
    this.path = null; // the open file, or * for all that is different
    this.message = '';
    this.files = [];
  }
  set(data) { this.changes.set(data); this.data = data; }
  take(files, stamp) {
    this.files = files;
    if (this.stamp !== stamp) { this.stamp = stamp; this.load(); }
  }
  load() {
    api('GET', `/workspaces/${this.ws}/files`).then((x) => { this.all = x; render(); }, () => {});
  }
  show(path) { this.home.open(path, this.ws); render(); }
  draw() {
    const one = this.path && this.path !== '*' ? this.path : '', f = one && this.files.find((x) => x.path === one), text = !!one && (!f || this.text) && f?.status !== 'deleted';
    this.changes.el.hidden = text;
    this.body.hidden = !text;
    const seg = (on, label, set) => h('button', { type: 'button', role: 'tab', 'aria-selected': String(on), onclick: () => { this.text = set; render(); } }, label);
    paint(this.bar, button('back', t('回到文件列表', 'Back to the files'), () => this.show('')), h('span', { className: 'el g1', title: one }, one ? pathOf(one) : t('全部改动', 'All changes')),
      f && f.status !== 'deleted' ? h('div', { className: 'seg', role: 'tablist' }, seg(text, t('全文', 'Whole file'), true), seg(!text, t('改动', 'Changes'), false)) : '',
      one && f?.status !== 'deleted' ? button('down', t(`下载 ${one}`, `Download ${one}`), (e) => act(e.currentTarget, async () => save(await fetchFile(this.ws, one), one.split('/').pop()))) : '');
    if (!text) { this.changes.only = one; return this.changes.sync(); }
    const key = one + (f ? this.stamp : '') + lang;
    if (key === this.key) return;
    this.key = key;
    fileBody(this.ws, one).then((x) => {
      if (key !== this.key) return x.release();
      this.release?.();
      this.release = x.release;
      this.body.replaceChildren(h('div', { className: 'paper' }, x.body));
    }, (e) => { if (key === this.key) this.body.replaceChildren(h('p', { className: 'nil' }, e.message)); });
  }
  // rows is this repository in the list. q is what the user looks for.
  rows(q, several) {
    const w = wsOf(this.ws), repo = repoOf(w), all = this.all?.files || [], show = (path) => this.show(path);
    if (several && repo?.scratch && !this.files.length) return '';
    const row = (path, f, depth = 0) => h('button', { type: 'button', className: 'frow', style: `--d:${depth}`, title: path, onclick: () => show(path) }, icon('file'), h('span', { className: 'el g1' }, f || q ? pathOf(path) : path.split('/').pop()), f ? h('span', { className: 'dim' }, FILE_STATES()[f.status]) : '');
    const has = (path) => !q || path.toLowerCase().includes(q);
    const changed = this.files.filter((f) => has(f.path)), notes = state.notes.filter((n) => n.workspaceId === this.ws);
    const tree = (dir, depth) => {
      const dirs = new Set(), files = [];
      for (const p of all) if (p.startsWith(dir)) { const rest = p.slice(dir.length), i = rest.indexOf('/'); if (i < 0) files.push(p); else dirs.add(rest.slice(0, i)); }
      return [...[...dirs].map((d) => { const full = dir + d + '/', on = this.dirs.has(full); return [h('button', { type: 'button', className: 'frow', style: `--d:${depth}`, 'aria-expanded': String(on), onclick: () => { if (!this.dirs.delete(full)) this.dirs.add(full); this.home.draw(); } }, icon('chev', 'turnc'), h('span', { className: 'el g1' }, d)), on ? tree(full, depth + 1) : '']; }), ...files.slice(0, 300).map((p) => row(p, null, depth)), files.length > 300 ? h('p', { className: 'nil' }, t(`还有 ${files.length - 300} 个，用上面的筛选找`, `${files.length - 300} more, use the filter above`)) : ''];
    };
    const hits = q ? all.filter((p) => has(p) && !changed.some((f) => f.path === p)) : [];
    if (several && q && !hits.length && !changed.length) return '';
    const s = syncOf(repo), said = s ? syncWord(s) : '', shut = several && !q && this.shut;
    // One that came along can go again, as long as nothing was done in it.
    const items = (e) => folderMenu(e, repo, w.with && !this.files.length && !w.accepted ? [['x', t('从这个对话里去掉', 'Take it out of this conversation'), () => act(null, () => api('DELETE', `/workspaces/${w.id}`))]] : []);
    const name = [repoIcon(repo), h('span', { className: 'el', title: repo?.path }, repo ? repoFull(repo) : '')];
    return h('section', { 'data-id': this.ws }, repo?.scratch ? '' : h('div', { className: 'frepo', oncontextmenu: items }, several ? h('button', { type: 'button', className: 'el fold2', 'aria-expanded': String(!shut), onclick: () => { this.shut = !this.shut; this.home.draw(); } }, icon('chev', 'turnc'), name) : name, said ? h('button', { type: 'button', className: 'link1', onclick: () => syncDialog(repo) }, said) : '', h('span', { className: 'g1' }), h('span', { className: 'dim' }, this.files.length ? t(`改了 ${this.files.length} 个`, `${this.files.length} changed`) : ''), button('more', t(`${repo.name} 的更多操作`, `More for ${repo.name}`), items)),
      shut ? '' : [notes.length ? h('button', { type: 'button', className: 'frow note4', onclick: () => show('*') }, icon('edit'), h('span', { className: 'g1' }, t(`${notes.length} 条批注还没发给 AI`, `${notes.length} note${notes.length > 1 ? 's' : ''} not sent yet`))) : '',
        changed.map((f) => row(f.path, f)), changed.length > 1 && !q ? h('button', { type: 'button', className: 'frow all1 dim', onclick: () => show('*') }, t('一起看全部改动', 'See all changes together')) : '',
        changed.length && (q ? hits.length : all.length) ? h('hr') : '',
        q ? [hits.slice(0, 200).map((p) => row(p)), hits.length > 200 ? h('p', { className: 'nil' }, t(`还有 ${hits.length - 200} 个，再写具体一点`, `${hits.length - 200} more, write more of the name`)) : '', !hits.length && !changed.length ? h('p', { className: 'nil' }, t('没有这样的文件。', 'No such file.')) : ''] : tree('', 0),
        !this.all ? h('p', { className: 'nil' }, t('正在读取…', 'Reading…')) : !all.length && !this.files.length ? h('p', { className: 'nil' }, t('还没有文件。', 'No files yet.')) : '', this.all?.more && !q ? h('p', { className: 'nil' }, t('文件太多，只列出前 20000 个。', 'Too many files, these are the first 20000.')) : '',
        w?.main && !repo?.folder && this.data?.dirty ? this.keep() : '']);
  }
  // keep is for the folder of the user itself, where nothing is applied later.
  keep() {
    const msg = h('input', { type: 'text', value: this.message, placeholder: t('提交说明', 'Commit message'), 'aria-label': t('提交说明', 'Commit message'), oninput: (e) => { this.message = e.target.value; } });
    return h('div', { className: 'ship' }, msg, h('button', { type: 'button', className: 'btn', onclick: async (e) => { if (await act(e.currentTarget, () => api('POST', `/workspaces/${this.ws}/commit`, { message: this.message }), t('已提交', 'Committed'))) { this.message = ''; this.changes.load(); } } }, t('提交全部改动', 'Commit all changes')));
  }
}
// pathOf shows the name of a file, and quieter where it is.
const pathOf = (path) => { const i = path.lastIndexOf('/') + 1; return [i ? h('span', { className: 'dim' }, path.slice(0, i)) : '', path.slice(i)]; };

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
// sure asks something that is answered with one button.
const sure = (title, text, yes) => new Promise((done) => {
  let ok = false;
  dialog(title, [h('p', { style: 'margin:0' }, text)], yes, () => (ok = true)).addEventListener('close', () => done(ok));
});
const field = (label, input, hint) => h('label', { className: 'field' }, h('span', {}, label), input, hint ? h('small', { className: 'dim' }, hint) : '');

// repoDialog adds a folder, and tells done about it.
function repoDialog(done = (r) => { if (!start.now) start.load(); start.now.repo = r.id; localStorage.start = JSON.stringify(start.now); }) {
  folderDialog(t('添加文件夹', 'Add a folder'), (name) => t(`将添加“${name}”。`, `“${name}” will be added.`), t('普通文件夹和 Git 仓库都可以。agent 在副本里工作，你点“采用”之前，原来的文件不会变。请只添加内容可信的文件夹：agent 会读取里面的文件，也可能运行里面的代码。', 'A plain folder or a Git repository. Agents work on a copy, and your files stay as they are until you apply a result. Only add folders whose content you trust: agents read the files and may run code in them.'), t('添加', 'Add'), async (path) => {
    const add = async (begin) => { const r = await api('POST', '/repos', { path, begin }); state = await api('GET', '/state'); await done(r); render(); return r; };
    try { return await add(false); } catch (e) {
      if (e.code !== 'empty' || !await beginIt()) throw e;
      return add(true);
    }
  });
}
// folderDialog lets the user go to a folder. at is where it begins; a folder
// that holds everything is only taken if it is given.
function folderDialog(title, will, hint, label, run, at0) {
  const path = h('input', { className: 'mono', required: true, 'aria-label': t('文件夹的完整路径', 'Full path of the folder'), oninput: () => { turn++; clearTimeout(typing); typing = setTimeout(() => show(path.value.trim(), true), 300); } });
  const list = h('div', { className: 'folders', role: 'group', 'aria-label': t('里面的文件夹', 'Folders inside') });
  const up = h('button', { type: 'button', className: 'btn', onclick: () => show(up.value) }, t('上一级', 'Up'));
  const note = h('small', { role: 'status' });
  let typing, turn = 0;
  // show lists what is inside a folder. While the user types, a path that does
  // not exist yet is no error.
  async function show(to, typed, first) {
    const mine = ++turn;
    clearTimeout(typing);
    let at;
    try { at = await api('GET', '/folders?path=' + encodeURIComponent(to)); } catch (e) {
      if (mine !== turn) return;
      if (first && to) return show('');
      if (typed) { list.replaceChildren(); note.textContent = ''; submit().disabled = false; } else toast(e.message, true);
      return;
    }
    if (mine !== turn) return;
    if (!typed) { path.value = at.path; path.scrollLeft = path.scrollWidth; }
    up.value = at.parent;
    up.disabled = !at.parent;
    const bad = at.tooBroad && (at0 === undefined || !at.path);
    submit().disabled = bad;
    note.textContent = bad ? t('范围太大，请点进里面的文件夹。', 'Too broad. Open a folder inside it.') : will(at.name || at.path);
    list.replaceChildren(...at.folders.map((f) => h('button', { type: 'button', className: 'navrow', onclick: () => show(f.path) },
      icon('fold'), h('span', { className: 'g1 el' }, f.name), f.git ? h('span', { className: 'tag1' }, 'Git') : '')),
    ...(at.folders.length ? [] : [h('p', { className: 'dim' }, t('里面没有其他文件夹。', 'No folders inside.'))]));
    list.scrollTop = 0;
  }
  const submit = () => d.querySelector('button.p');
  const d = dialog(title, [
    h('div', { className: 'field' }, h('div', { className: 'pathrow' }, up, path), list, note),
    h('small', { className: 'dim' }, hint),
  ], label, (b) => act(b, () => run(path.value.trim())));
  // Folders tend to be next to each other.
  const last = at0 ? '' : state.repos.findLast((r) => !r.got && !r.scratch)?.path.replace(/[\\/][^\\/]*$/, '');
  show(at0 || (/^[A-Za-z]:$/.test(last) ? last + '\\' : last) || '', false, true);
}
function repoSettings(r) {
  const base = h('input', { value: r.baseBranch, className: 'mono', required: true });
  const setup = h('textarea', { rows: 4, value: r.setup, className: 'mono', placeholder: 'cp "$TENGEN_REPO_PATH/.env" .\nnpm install' });
  const check = h('input', { value: r.check || '', className: 'mono', spellcheck: false, placeholder: 'node --test' }), guess = h('span');
  api('GET', `/repos/${r.id}/check`).then((x) => { if (x.guess && !check.value) guess.replaceChildren(h('button', { type: 'button', className: 'link1', onclick: () => { check.value = x.guess; guess.replaceChildren(); } }, t(`填入 ${x.guess}`, `Use ${x.guess}`))); }, () => {});
  const ask = h('textarea', { rows: 3, value: r.ask || '', className: 'mono', spellcheck: false, placeholder: 'agent.mjs setup\nagent.mjs autostart' });
  const remove = h('button', { type: 'button', className: 'btn red', onclick: async (e) => { if (await act(e.currentTarget, () => api('DELETE', `/repos/${r.id}`))) { d.close(); go('home'); } } }, t('从列表移除', 'Remove from list'));
  const s = syncOf(r), word = s ? syncWord(s) : '';
  const d = dialog(r.folder ? t('文件夹的设置', 'Settings of the folder') : t('仓库的设置', 'Settings of the repository'), [
    h('div', { className: 'rtop' }, repoIcon(r), h('span', { className: 'g1' }, h('span', {}, repoFull(r)), h('small', { className: 'dim' }, r.path)), s?.name ? h('button', { type: 'button', className: 'btn', onclick: () => syncDialog(r) }, word || t('和 GitHub 同步…', 'GitHub…')) : ''),
    r.folder ? '' : field(t('基准分支', 'Base branch'), base, t('新任务从这个分支开出，也合并回这里。', 'New tasks branch off here and merge back here.')),
    field(t('初始化脚本', 'Setup script'), setup, t('在每个新副本里先运行它，再启动 agent。$TENGEN_REPO_PATH 是原来的路径。', 'Runs in every new copy before the agent starts. $TENGEN_REPO_PATH is the original path.')),
    h('div', { className: 'gs1' }, guess, field(t('检查命令', 'Check'), check, t('AI 做完时，和你点“采用”之前，由 Tengen 自己在副本里运行，把结果显示在“采用”旁边。没通过会退回给 AI 改一次。不填就不检查。', 'Tengen runs it itself in the copy when an agent is done and before a result is applied, and shows what came out. If it fails, the agent gets one more try. Leave it empty for no check.'))),
    field(t('一律先问我的命令', 'Always ask me first'), ask, t('每行一条，命令里含有这些字就只能由你批准，负责人不能代批。适合会改电脑设置、发布或花钱的命令。Claude Code 和 Antigravity 会先停下来问；Codex 在自己的沙箱里运行时不一定会问，只会事先告诉它不要运行。', 'One per line. Whatever contains one of these can only be approved by you, not by the lead. For commands that change your computer, publish or cost money. Claude Code and Antigravity stop and ask; Codex may not ask for what stays inside its sandbox, and is only told beforehand.')),
    h('div', {}, h('button', { type: 'button', className: 'btn', onclick: (e) => act(e.currentTarget, async () => {
      const w = state.workspaces.find((y) => y.repoId === r.id && y.main);
      if (!termsOf(w.id).length) await api('POST', `/workspaces/${w.id}/terminals`, { agent: 'shell' });
      state = await api('GET', '/state');
      d.close();
      openTask(taskIdOf(w));
    }) }, r.folder ? t('打开原文件夹', 'Open the original folder') : t('打开主仓库', 'Open the main checkout')), h('small', { className: 'dim' }, ' ', t('在里面使用终端', 'To use a terminal in it'))),
    h('div', {}, remove, h('small', { className: 'dim' }, ' ', t('不会删除磁盘上的文件。重新添加后，设置和项目记录都会回来', 'Leaves the files on disk. Settings and the project record come back if you add it again'))),
  ], t('保存', 'Save'), (b) => act(b, () => api('PATCH', `/repos/${r.id}`, { baseBranch: base.value.trim(), setup: setup.value, check: check.value, ask: ask.value })), 'wide');
}

// recordView shows what was done in a project. The lead writes it; the user only
// reads, unless something has to be put right.
async function recordView(r) {
  const x = await act(null, () => api('GET', `/repos/${r.id}/record`));
  if (!x) return;
  const save = (b, text, off) => act(b, async () => { await api('PATCH', `/repos/${r.id}/record`, { text, was: x.text, off }); Object.assign(x, { text, off }); });
  const body = h('div', { className: 'recs' }), foot = h('div', { className: 'ops recf' });
  const draw = () => {
    const at = x.text.search(/^## \d{4}-\d\d-\d\d /m), top = (at < 0 ? x.text : x.text.slice(0, at)).trim(), entries = at < 0 ? [] : x.text.slice(at).split(/\n(?=## \d{4}-\d\d-\d\d )/).reverse();
    paint(body, !x.text ? h('p', { className: 'dim' }, t('还没有记录。采用第一个结果后，这里会自动出现。', 'Nothing yet. The first entry comes when you apply a result.')) : '', top ? h('section', {}, markdown(top, h)) : '',
      entries.map((e) => { const [, day, name, rest] = e.match(/^## (\S+) (.*)\n?([^]*)$/); return h('section', {}, h('header', {}, h('b', { className: 'g1' }, name), h('time', { className: 'dim' }, day)), markdown(rest.trim(), h)); }));
    const keeps = h('input', { type: 'checkbox', checked: !x.off, onchange: async (e) => { if (!await save(e.target, x.text, !e.target.checked)) e.target.checked = !x.off; } });
    paint(foot, h('label', { className: 'check g1' }, keeps, t('继续记录，并带进新对话', 'Go on with it and tell new conversations')), h('button', { type: 'button', className: 'btn', onclick: edit }, t('修改', 'Edit')));
  };
  const edit = () => {
    const all = h('textarea', { rows: 16, value: x.text, 'aria-label': t('项目记录', 'Project record') });
    paint(body, all);
    paint(foot, h('span', { className: 'g1 dim' }, t('写在最上面的话，每个新对话都会带上。', 'What stands at the top goes to every new conversation.')), h('button', { type: 'button', className: 'btn', onclick: draw }, t('取消', 'Cancel')), h('button', { type: 'button', className: 'btn p', onclick: async (e) => { if (await save(e.currentTarget, all.value.trim(), x.off)) draw(); } }, t('保存', 'Save')));
    all.focus();
  };
  draw();
  dialog(t(`${r.name} 的项目记录`, `Record of ${r.name}`), [h('p', { className: 'dim' }, t('由负责人在做完任务时写好，采用结果后自动记在这里，不用你动手。新对话会带上最近几条，所以会发给你选的 AI。只存在这台电脑上，不会放进项目。', 'The lead writes it when a task is done, and it is added here when you apply the result. New conversations get the latest entries, so they are sent to the agent you choose. It stays on this computer and out of the project.')), body, foot], '', null, 'wide');
}

function removeTask(task) {
  const remove = async (list, force) => {
    const dirty = [], lost = [];
    for (const w of list) {
      try {
        removing.add(w.id);
        const out = await api('DELETE', `/workspaces/${w.id}${force ? '?force=1' : ''}`).finally(() => removing.delete(w.id));
        if (out.keptBranch) toast(t(`分支 ${w.branch} 有未合并的提交，已保留。`, `Branch ${w.branch} has unmerged commits and was kept.`));
      } catch (e) {
        const changes = force ? null : await api('GET', `/workspaces/${w.id}/diff`).catch(() => null);
        const left = e.message.match(/^helpers have results that were not taken over: (.*)$/)?.[1];
        if (!left && !changes?.dirty && !(changes?.commits && repoOf(w)?.folder)) throw e;
        if (left) lost.push(...left.split('; '));
        dirty.push(w);
      }
    }
    state = await api('GET', '/state').catch(() => state);
    if (!dirty.length) go('home');
    else setTimeout(() => dialog(t('还有没采用的文件', 'Some files were not applied'), [h('p', { style: 'margin:0' }, t('继续会永久丢弃它们，无法恢复。', 'Going on discards them for good.')), lost.length ? h('div', {}, h('p', { className: 'dim', style: 'margin:0 0 4px' }, t('这些帮手做的内容，负责人没有合并：', 'The lead has not taken over what these helpers made:')), h('ul', { className: 'left1' }, lost.map((x) => h('li', {}, x)))) : ''],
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
    hits = [{ icon: icon('plus'), name: t('新对话', 'New conversation'), run: () => go('new') }, { icon: icon('list'), name: t('总览', 'Overview'), run: () => go('home') }, { icon: icon('fold'), name: t('添加文件夹', 'Add a folder'), run: () => repoDialog() }, { icon: icon('gear'), name: t('设置', 'Settings'), run: () => settings('repos') },
      ...tasks().sort((a, b) => rank[overall(taskTerms(b))] - rank[overall(taskTerms(a))]).map((x) => ({ icon: mark(overall(taskTerms(x))), name: x.name, note: x.repo?.scratch ? '' : placeOf(x.repo), run: () => openTask(x.id) }))]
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
// Whoever is typing when the box goes away does not mean the shortcut.
let typedAt = 0;
addEventListener('input', () => { typedAt = Date.now(); }, true);
addEventListener('submit', () => { typedAt = 0; }, true);
addEventListener('pointerdown', () => { typedAt = 0; }, true);
addEventListener('keydown', (e) => {
  if (isQuickKey(e)) { e.preventDefault(); return quickOpen(); }
  if (e.key.toLowerCase() === 'n' && Date.now() - typedAt > 2000 && !e.ctrlKey && !e.metaKey && !e.altKey && state && !document.querySelector('dialog[open]') && !e.target.closest('input, textarea, select, .xterm, [popover]')) { e.preventDefault(); go('new'); }
});

// dataPart tells where everything is kept, and moves it to another disk.
async function dataPart(d, box) {
  const names = { tengen: t('Tengen 的数据：对话列表、文件副本、装好的命令行工具', 'Tengen: list of conversations, copies of files, installed tools'), 'claude-projects': t('Claude Code 的对话原文', 'Conversations of Claude Code'), 'codex-sessions': t('Codex 的对话原文', 'Conversations of Codex'), 'antigravity-brain': t('Antigravity 的对话原文', 'Conversations of Antigravity'), 'antigravity-conversations': t('Antigravity 的对话索引', 'Index of the conversations of Antigravity') };
  const list = h('div', { className: 'stores' }, h('p', { className: 'dim' }, t('正在计算大小…', 'Adding up the sizes…')));
  const to = h('input', { type: 'text', spellcheck: false, placeholder: t('例如 D:\\Tengen', 'Such as D:\\Tengen'), 'aria-label': t('新的位置', 'New location') }), all = h('input', { type: 'checkbox' });
  const can = host && !places_?.now, quote = (s) => (/[^\w:\\/.-]/.test(s) ? `"${s}"` : s), shell = h('code', {});
  const line = () => { shell.textContent = `tengen move ${all.checked ? '--transcripts ' : ''}${quote(to.value.trim() || t('<新的文件夹>', '<new folder>'))}`; };
  to.addEventListener('input', line); all.addEventListener('change', line); line();
  const where = places_ && (places_.list.length || places_.now) ? field(t('在哪里运行', 'Where it runs'), pill(places_.now ? `WSL · ${places_.now}` : 'Windows', (e) => menuOf(e.currentTarget, ['', ...new Set([...places_.list, places_.now].filter(Boolean))].map((n) => [n === places_.now ? 'kept' : '', n ? `WSL · ${n}` : 'Windows', () => { if (n !== places_.now) host('place:' + n); }])))) : '';
  box.className = 'part1';
  box.append(where, h('h3', {}, t('数据存放位置', 'Where the data is')), list, field(t('移到这个文件夹', 'Move to this folder'), to),
    h('label', { className: 'check' }, all, h('span', {}, t('各家的对话原文也一起移动', 'Also move the conversations of the CLIs'))),
    h('p', { className: 'dim' }, t('原来的位置会留下一个链接，路径不变，已有的对话都能接着用。先复制并核对，再删除原来的文件。移动各家的对话原文前，请先关掉在 Tengen 之外运行的 Claude Code、Codex 和 Antigravity。', 'A link stays at the old place, so paths and conversations go on working. Files are copied and checked before the old ones are deleted. Before you move the conversations of the CLIs, close those that run outside of Tengen.')),
    can ? h('div', { className: 'ops end' }, h('button', { type: 'button', className: 'btn', onclick: () => {
    const path = to.value.trim();
    if (!/^[a-z]:[\\/]./i.test(path)) { toast(t('请写完整的路径，例如 D:\\Tengen', 'Write the full path, such as D:\\Tengen'), true); return; }
    host((all.checked ? 'move+:' : 'move:') + path);
    d.close();
    } }, t('关闭窗口并移动', 'Close the window and move'))) : h('p', {}, t('先停止 Tengen，再运行：', 'Stop Tengen, then run: '), shell));
  const got = await api('GET', '/storage').catch(() => null);
  if (!box.isConnected || !got) return;
  const size = (n) => (n >= 1e9 ? (n / 1e9).toFixed(1) + ' GB' : Math.round(n / 1e6) + ' MB');
  list.replaceChildren(...got.map((p) => h('div', { className: 'store1' }, h('span', {}, names[p.name] || p.name, h('code', { className: 'dim' }, p.real)), h('span', { className: 'num dim' }, size(p.size)))));
}

function showLogin() {
  const input = h('input', { type: 'text', autofocus: true, required: true, placeholder: 'http://127.0.0.1:7420/#token=…' });
  app.replaceChildren(h('div', { className: 'login' }, h('h1', {}, t('需要访问令牌', 'A token is needed')),
    h('p', { className: 'dim' }, t('运行 tengen url，打开它给出的完整链接；也可以把链接贴在这里。', 'Run "tengen url" and open the full link, or paste it here.')),
    h('form', { onsubmit: (e) => { e.preventDefault(); localStorage.token = input.value.trim().replace(/^.*token=/, ''); location.reload(); } }, input, h('button', { className: 'btn p' }, t('进入', 'Continue')))));
}

// ---------- page ----------

const app = document.getElementById('app');
const offline = h('div', { className: 'offline', hidden: true });
const topL = h('div', { className: 'topl' }), topR = h('div', { className: 'topr' });
const rail = h('nav', { id: 'rail' });
const side = h('nav', { id: 'side' });
const drawer = () => innerWidth <= 1000; // the list lies over the page then, see style.css
let panel = 'list'; // what the side bar shows: list, waiting or away
let fromAway = ''; // the open conversation, if it is archived
const head = h('header', { className: 'hd' });
const board = h('div', { className: 'list' });
const fresh = h('div', { className: 'new' }, h('h1', {}), start.box.el, start.bar, start.news, start.extra);
const panesRow = h('div', { className: 'panes' });
const work = h('div', { className: 'wk' }, panesRow);
const notice = h('div', { className: 'nil' });
const top_ = h('header', { id: 'top' }, topL, head, topR); // what is empty in it moves the window
const main = h('main', {}, offline, notice, board, fresh, work);
const shell = h('div', { className: 'shell', onclick: (e) => { if (e.target.closest('main')) shell.classList.remove('nav'); } }, top_, rail, side, main);
app.append(shell);
applyTheme();
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', applyTheme);

// In the Windows app the page draws the title bar, and tells the program around
// it when that is dragged or a button is pressed.
const host = window.chrome?.webview ? (text) => window.chrome.webview.postMessage(text) : null;
let maximized = false;
let places_ = null; // where the program around the page can run Tengen
if (host) {
  document.documentElement.classList.add('framed');
  // What the buttons at the top do. tengenWindow is called by the window when it
  // has been maximised or restored.
  window.tengenApp = { minimize: () => host('min'), toggleMaximize: () => host('max'), close: () => host('close'), isMaximized: () => maximized, theme: () => host('theme:' + (matchMedia('(prefers-color-scheme: dark)').matches && localStorage.theme === 'system' || !['light', 'system'].includes(localStorage.theme) ? 'dark' : 'light')) };
  window.tengenWindow = (max) => { maximized = max; document.documentElement.classList.toggle('max', max); render(); refitAll(); };
  window.tengenPlaces = (p) => { places_ = p; render(); };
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
  window.tengenApp.theme();
  tellNotify();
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
    ['gauge', t('token 用量', 'Tokens used'), () => tokenView(w.id)],
    ['copy', t('复制标题', 'Copy the title'), () => act(null, () => navigator.clipboard.writeText(x.name), t('已复制', 'Copied'))],
    ...(leadOf(w.id)?.team?.length ? [[leadOf(w.id).decides ? 'kept' : 'idle', t('批准先由负责人判断', 'The lead decides on permissions'), () => act(null, () => editTask(x, { decides: !leadOf(w.id).decides }))], [leadOf(w.id).autoModel ? 'kept' : 'idle', t('按难度选型号', 'Models by difficulty'), () => act(null, () => editTask(x, { autoModel: !leadOf(w.id).autoModel }))]] : []),
    null,
    ...(busy ? [['stop', t('停止', 'Stop'), () => act(null, () => api('POST', `/tasks/${x.id}/stop`))]] : []),
    archived ? ['box', t('取消归档', 'Put back'), () => act(null, () => editTask(x, { archived: false }))] : ['box', t('归档', 'Archive'), () => archive(x), busy ? t('还在工作，先停止', 'At work, stop it first') : ''],
    ['trash', t('删除…', 'Delete…'), () => removeTask(x), '', 'red'],
  ]);
}

function folderMenu(e, r, more = []) {
  menuAt(e, [
    ...more,
    ['plus', t('新对话', 'New conversation'), () => newIn(r.id)],
    ['copy', t('复制路径', 'Copy the path'), () => act(null, () => navigator.clipboard.writeText(r.path), t('已复制', 'Copied'))],
    ['list', t('项目记录', 'Project record'), () => recordView(r)],
    !r.folder && ['web', t('和 GitHub 同步…', 'GitHub…'), () => syncDialog(r)],
    ['gear', t('设置', 'Settings'), () => repoSettings(r)],
  ].filter(Boolean));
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
  paint(topL, button('side', t('显示或隐藏侧栏', 'Show or hide the side bar'), () => { if (drawer()) shell.classList.toggle('nav'); else { localStorage.side = localStorage.side === 'off' ? 'on' : 'off'; render(); } }), h('span', { className: 'brand' }, h('img', { src: 'logo.svg', alt: '', width: 20, height: 20 }), h('b', {}, 'Tengen')));
  paint(topR, host ? h('span', { className: 'winb' }, ['min', 'max', 'close'].map((k) => h('button', { type: 'button', className: k, tabIndex: -1, title: { min: t('最小化', 'Minimise'), max: maximized ? t('还原', 'Restore') : t('最大化', 'Maximise'), close: t('关闭', 'Close') }[k], 'aria-label': { min: t('最小化', 'Minimise'), max: t('最大化', 'Maximise'), close: t('关闭', 'Close') }[k], onclick: { min: window.tengenApp?.minimize, max: window.tengenApp?.toggleMaximize, close: window.tengenApp?.close }[k] }, icon(k === 'max' && maximized ? 'winr' : 'win' + k)))) : '');
  // What is taken out of the archive is in the list again.
  const open = view.page === 'task' ? every.find((x) => x.id === view.task) : null, stored = open?.list[0]?.archived ? open.id : '';
  if (panel === 'away' && fromAway && open?.id === fromAway && !stored) panel = 'list';
  fromAway = stored;
  const calls = list.filter((x) => overall(taskTerms(x)) === 'blocked'), news = list.filter((x) => !calls.includes(x) && taskTerms(x).some((y) => y.unread || look(y) === 'error'));
  const shownSide = () => (drawer() ? shell.classList.contains('nav') : localStorage.side !== 'off');
  // A click on what is open closes it.
  const turn = (id) => { const same = panel === id && (view.page !== 'home' || id !== 'list'); panel = id; if (drawer()) shell.classList.toggle('nav', !(same && shownSide())); else localStorage.side = same && shownSide() ? 'off' : 'on'; render(); };
  const spot = (name, label, onclick, on, extra = '') => h('button', { type: 'button', className: 'rb' + (on === 'half' ? ' half' : ''), title: label, 'aria-label': label, 'aria-pressed': String(on === true), 'data-id': name, onclick }, icon(name), extra);
  // One of them is lit: the overview, or else what the side bar has.
  const at = shownSide() ? panel : '', lit = (id) => at === id && (view.page === 'home' ? 'half' : true);
  paint(rail, spot('layers', t('对话', 'Conversations'), () => turn('list'), at === 'list' && view.page !== 'home'),
    spot('bell', calls.length ? t(`等你处理：${calls.length} 个对话`, `Waiting for you: ${calls.length}`) : t('等你处理', 'Waiting for you'), () => turn('waiting'), lit('waiting'), calls.length ? h('span', { className: 'bdg' }, calls.length) : news.length ? h('span', { className: 'bdg fresh' }) : ''),
    spot('list', t('总览', 'Overview'), () => go('home'), view.page === 'home'),
    spot('box', t('已归档', 'Archived'), () => turn('away'), lit('away')),
    spot('gauge', t('额度与账号', 'Usage and accounts'), accountsDialog),
    h('span', { className: 'g1' }),
    button('help', t('使用帮助', 'Help'), (e) => menuOf(e.currentTarget, [['play', t('新手引导', 'Tour'), () => guide.tour()], ['list', t('全部功能', 'Everything there is'), () => guide.overview()]]), { className: 'ib helpb' }),
    button('sun', t('外观', 'Appearance'), (e) => menuOf(e.currentTarget, [...[['dark', t('深色', 'Dark')], ['light', t('浅色', 'Light')], ['system', t('跟随系统', 'Same as the system')]].map(([id, label]) => [(localStorage.theme || 'dark') === id ? 'kept' : '', label, () => { localStorage.theme = id; applyTheme(); }]),
      ['', lang === 'zh' ? 'English' : '中文', () => { lang = localStorage.lang = lang === 'zh' ? 'en' : 'zh'; tellNotify(); document.documentElement.lang = lang; render(); }], ['', t('通知…', 'Notifications…'), () => settings('notify')], ['', t('数据存放位置…', 'Where the data is…'), () => settings('data')]])));
  if (side.querySelector('.rename') === document.activeElement && renaming) return; // a name is being written
  const scroll = side.querySelector('.tree')?.scrollTop || 0;
  const only = state.repos.find((r) => r.id === localStorage.only && !r.scratch) || (localStorage.only === SCRATCH ? SCRATCH : null); // whose conversations the list has
  const last = (x) => Math.max(ms(x.at), ...x.list.flatMap((w) => [ms(w.acceptedAt), ...termsOf(w.id).filter((y) => y.agent !== 'shell').map((y) => ms(y.startedAt))]));
  // What was applied last and is only on this computer.
  const kept1 = (x) => x.list.flatMap(placesOf).some((w) => { const s = syncOf(repoOf(w)); return !!s?.name && s.up > 0 && !s.aside && !!s.of?.includes(w.id); });
  const names1 = (x) => { const l = reposOf(x); return l.length ? placeOf(l[0]) + (l.length > 1 ? ` +${l.length - 1}` : '') : ''; };
  const row = (x) => {
    const terms = taskTerms(x), s = overall(terms), x0 = terms.findLast((y) => look(y) === s && !y.parent) || terms.find((y) => look(y) === s);
    const kept = x.list.some((w) => w.accepted) && s === 'done', here = kept1(x), late = s === 'working' && terms.find(slow);
    // A line for what goes on. What is done is only its name.
    const doing = !x0 ? '' : s === 'blocked' || s === 'error' ? saidBy(x0) || stateText(x0) : late ? slow(late) : s === 'working' ? (x0.compacting ? t('正在压缩上下文', 'Summarizes its context') : x0.status.msg || t('正在处理', 'At work')) : s === 'done' && x0.planning ? t('计划好了，等你同意', 'The plan waits for you') : here ? t('没上传', 'Not uploaded') : '';
    const crew = here && s === 'done' ? [] : [...new Set([...x.list, ...x.copies].flatMap((w) => termsOf(w.id)).filter((y) => y.agent !== 'shell').map((y) => y.agent))];
    if (renaming === x.id) {
      const done = (save) => { if (renaming !== x.id) return; renaming = null; const name = input.value.trim(); if (save && name && name !== x.name) act(null, () => editTask(x, { name })); render(); };
      const input = h('input', { className: 'rename', value: x.name, maxLength: 60, 'aria-label': t('名称', 'Name'), onblur: () => done(true), onkeydown: (e) => { if (e.key === 'Enter' && !e.isComposing) done(true); if (e.key === 'Escape') done(false); } });
      return h('div', { className: 'it two' + (doing ? '' : ' flat'), 'data-id': x.id }, mark(kept ? 'kept' : s), input);
    }
    return h('button', { type: 'button', oncontextmenu: (e) => taskMenu(e, x), style: `--n:${crew.length}`, className: 'it two' + (doing ? '' : ' flat') + (terms.some((y) => y.unread) ? ' unread' : ''), title: [x.name, ...reposOf(x).map(placeOf), when(new Date(last(x)).toISOString())].filter(Boolean).join('\n'), 'data-id': x.id, 'aria-current': view.task === x.id ? 'page' : null, onclick: () => openTask(x.id) }, mark(kept ? 'kept' : s),
      h('span', { className: 'el name' }, x.name), h('span', { className: 'dim el of1' }, x.list[0]?.pinned ? icon('pin') : '', only ? when(new Date(last(x)).toISOString()) : names1(x)),
      doing ? [h('span', { className: 'crew' }, crew.map((a) => agentIcon(a))), h('span', { className: 'el doing ' + (s === 'blocked' || late ? 'amb' : s === 'error' ? 'red' : 'dim') }, doing)] : '');
  };
  // What is only here, or only there, in a number next to the folder.
  const syncMark = (r) => { const s = syncOf(r), up = s?.name && s.up && !s.aside, down = s?.name && s.down; return up || down ? h('button', { type: 'button', className: 'upn', title: [down ? t(`${hosted(s)} 上有 ${s.down} 个新提交`, `${s.down} new on ${hosted(s)}`) : '', up ? t(`有 ${s.up} 个提交还没上传到 ${hosted(s)}`, `${s.up} not uploaded to ${hosted(s)}`) : ''].filter(Boolean).join('\n'), onclick: () => syncDialog(r) }, down ? `↓${s.down}` : '', up ? `↑${s.up}` : '') : ''; };
  const none = (text) => h('p', { className: 'nil' }, text), title = (text) => h('div', { className: 'fd' }, h('span', { className: 'g1' }, text));
  const panels = {
    waiting: () => [h('div', { className: 'fd' }, h('span', { className: 'g1' }, t('等你处理', 'Waiting for you')), button('gear', t('通知设置', 'Notifications'), () => settings('notify'), { className: 'ib keep1' })), calls.length ? calls.slice().reverse().map(row) : none(t('现在没有要你处理的事。', 'Nothing waits for you.')), news.length ? [title(t('有新结果', 'New results')), news.slice().reverse().map(row)] : ''],
    away: () => [title(t('已归档', 'Archived')), away.length ? away.map(row) : none(t('还没有归档的对话。右键点一个对话，可以把它收到这里。', 'Nothing is archived. Right-click a conversation to put it here.'))],
  };
  // The list is in the order in which one may need it: what waits, what goes on,
  // and then by the day.
  const mine = list.filter((x) => !only || (only === SCRATCH ? !reposOf(x).length : reposOf(x).includes(only))).sort((a, b) => last(b) - last(a));
  const today = new Date().setHours(0, 0, 0, 0), groups = [[t('等你处理', 'Waiting for you'), []], [t('正在工作', 'At work'), []], [t('置顶', 'Pinned'), []], [t('今天', 'Today'), []], [t('这几天', 'These days'), []], [t('更早', 'Earlier'), []]];
  for (const x of mine) { const s = overall(taskTerms(x)), at = last(x); groups[s === 'blocked' ? 0 : s === 'working' ? 1 : x.list[0]?.pinned ? 2 : at >= today ? 3 : at >= today - 6 * 864e5 ? 4 : 5][1].push(x); }
  const repos = state.repos.filter((r) => !r.scratch), pickOnly = (id) => () => { localStorage.only = id; render(); };
  const choose = (e) => menuOf(e.currentTarget, [[only ? '' : 'kept', t('全部对话', 'All conversations'), pickOnly('')], ...repos.map((r) => [only === r ? 'kept' : repoSign(r), placeOf(r), pickOnly(r.id)]), list.some((x) => x.repo?.scratch) && [only === SCRATCH ? 'kept' : 'chat', t('不用文件夹的', 'Without a folder'), pickOnly(SCRATCH)]]);
  paint(side, h('div', { className: 'tree' }, panels[panel] ? panels[panel]() : [
    h('button', { type: 'button', className: 'it', 'aria-current': view.page === 'new' ? 'page' : null, onclick: () => (only ? newIn(only.id || SCRATCH) : go('new')) }, icon('plus'), h('span', { className: 'g1' }, t('新对话', 'New conversation')), h('kbd', { className: 'x' }, 'N')),
    list.length ? h('div', { className: 'fd only1', oncontextmenu: (e) => (only?.id ? folderMenu(e, only) : e.preventDefault()) }, h('button', { type: 'button', className: 'pill', title: t('只看哪个仓库的对话', 'Whose conversations'), onclick: choose }, only ? icon(only === SCRATCH ? 'chat' : state.sync?.[only.id]?.page ? 'github' : 'fold') : '', h('span', { className: 'el' }, only ? (only === SCRATCH ? t('不用文件夹的', 'Without a folder') : placeOf(only)) : t('全部对话', 'All conversations')), icon('pick')), h('span', { className: 'g1' }), only?.id ? [syncMark(only), button('gear', t(`${only.name} 的设置`, `Settings of ${only.name}`), () => repoSettings(only))] : '') : '',
    groups.map(([name, l]) => (l.length ? [h('div', { className: 'gd' }, name), l.map(row)] : '')),
    mine.length || !only ? '' : none(t('这里还没有对话。', 'No conversations here yet.')),
  ]), quota());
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
  offline.textContent = t('和 Tengen 断开了，正在重连…', 'Lost the connection to Tengen, reconnecting…');
  if (view.page === 'task' && !task_()) Object.assign(view, { page: 'home', task: null });
  places.clear();
  arrived();
  document.querySelector('.menu.repop')?.redraw();
  for (const [key, talk] of talks) if (!wsOf(talk.ws) || talk.child && !state.terminals.some((x) => x.id === talk.child)) talks.delete(key);
  renderFrame();
  const waiting = state.preparing || state.prepError;
  notice.hidden = !waiting || view.page === 'task';
  notice.className = 'nil' + (state.prepError ? ' red' : '');
  notice.textContent = state.prepError ? t('Tengen 需要 Git，但没能下载。请检查网络后重新打开，或自己安装 Git for Windows。', 'Tengen needs Git, which could not be downloaded. Check your connection and open it again, or install Git for Windows yourself. ') + state.prepError : t('正在准备：第一次使用要下载 Git，约 60 MB，只需一次。', 'Getting ready: the first start downloads Git, about 60 MB. This happens only once.');
  board.hidden = view.page !== 'home';
  fresh.hidden = view.page !== 'new';
  work.hidden = view.page !== 'task';
  if (view.page === 'new' && head.firstChild) head.replaceChildren();
  if (view.page === 'home') renderHome();
  if (view.page === 'new') { fresh.firstChild.textContent = t('想让它们做什么？', 'What should they do?'); start.draw(); }
  if (view.page === 'task') renderTask(task_());
  if (accountsBox) drawAccounts();
  settingsBox?.draw();
  syncPanes();
  // Who has never seen the page gets shown around, unless somebody is at work.
  if (!guide.first) guide.hint(); else if (!state.terminals.length) guide.tour(); else guide.later();
}

setInterval(() => { if (view.page === 'task' && state && !document.hidden) for (const m of members()) if (m.x && shown(m)) for (const [x, key] of [[m.x, m.key], ...crewOf(m.x).map(({ y }) => [y, y.id])]) if (look(x) === 'working') talks.get(key)?.load(); }, 1500);
const guide = makeGuide({ h, t, icon, state: () => state, go, dialog, toast, isMac });
let breadth = '';
// Out of sight it has no width, which says nothing about the window.
new ResizeObserver(() => { if (!panesRow.clientWidth) return; const now = panesRow.clientWidth < 820 ? 'slim' : panesRow.clientWidth < 980 ? 'mid' : ''; if (now === breadth) return; breadth = panesRow.dataset.w = now; render(); }).observe(panesRow);
addEventListener('focus', render);
document.documentElement.lang = lang;
if (localStorage.token) connect(); else showLogin();

