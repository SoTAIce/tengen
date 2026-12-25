// The guide: a short tour of the page, hints where something shows up for the
// first time, and a list of everything there is.
//
// The page passes in what this needs of it, see the end of app.js.

export default function guide({ h, t, icon, state, go, dialog, toast, isMac }) {
  const seen = new Set(JSON.parse(localStorage.hints || '[]'));
  const remember = (...ids) => { for (const id of ids) seen.add(id); localStorage.hints = JSON.stringify([...seen]); };
  const visible = (el) => { const b = el?.getBoundingClientRect(); return !!b && b.width > 0 && b.height > 0 && b.bottom > 0 && b.right > 0 && b.top < innerHeight && b.left < innerWidth; };
  const find = (at) => [...document.querySelectorAll(at)].find(visible);
  let open = null;

  // bubble points at a part of the page. It keeps to it when the page changes.
  function bubble(at, content, { dim, onclose }) {
    close();
    const ring = h('div', { className: 'gring' + (dim ? ' dim1' : '') }), box = h('div', { className: 'gbox', role: 'dialog', 'aria-live': 'polite' }, content);
    const el = h('div', { className: 'guide', popover: 'manual' }, ring, box);
    document.body.append(el);
    el.showPopover();
    const place = () => {
      if (!el.isConnected) return;
      const target = at && find(at), b = target?.getBoundingClientRect(), w = box.offsetWidth, high = box.offsetHeight, gap = 12;
      if (at && !target && !dim) return close();
      ring.hidden = !b;
      if (b) {
        Object.assign(ring.style, { left: b.left - 4 + 'px', top: b.top - 4 + 'px', width: b.width + 8 + 'px', height: b.height + 8 + 'px' });
        const right = b.right + gap + w < innerWidth, left = b.left - gap - w > 0, below = b.bottom + gap + high < innerHeight, wide = b.width > innerWidth * 0.4;
        const x = !wide && right ? b.right + gap : !wide && left ? b.left - gap - w : Math.min(Math.max(8, b.left), innerWidth - w - 8);
        const y = !wide && (right || left) ? Math.min(Math.max(8, b.top - 4), innerHeight - high - 8) : below ? b.bottom + gap : Math.max(8, b.top - gap - high);
        Object.assign(box.style, { left: x + 'px', top: y + 'px' });
      } else Object.assign(box.style, { left: (innerWidth - w) / 2 + 'px', top: (innerHeight - high) / 2 + 'px' });
      open.frame = requestAnimationFrame(place);
    };
    open = { el, onclose };
    place();
    box.querySelector('.btn.p')?.focus({ preventScroll: true });
  }
  function close() {
    if (!open) return;
    cancelAnimationFrame(open.frame);
    open.el.remove();
    const { onclose } = open;
    open = null;
    onclose?.();
  }

  // ---------- the tour ----------

  const steps = () => [
    [null, t('欢迎使用 Tengen', 'Welcome to Tengen'), t('它让 Claude Code、Codex 和 Antigravity 在同一个窗口里替你干活。花一分钟看看怎么用。', 'It lets Claude Code, Codex and Antigravity work for you in one window. Take a minute to see how.')],
    ['.new .box', t('说出你想要的结果', 'Say what you want'), t('写清楚结果就行，按 Enter 开始。打 @ 可以写明谁做哪部分，例如“@Codex 写代码，@Antigravity 查资料”。', 'Describe the result and press Enter. With @ you say who does which part, such as “@Codex writes the code, @Antigravity looks things up”.')],
    ['.new .box .tools.g1 .pill', t('选一个文件夹', 'Choose a folder'), t('它们在副本里工作，你点“采用”之前，原来的文件不会变。只是聊聊就选“不用文件夹”。', 'They work on a copy. Your files stay as they are until you apply a result. To just talk, choose no folder.')],
    ['.ways', t('三种做法', 'Three ways'), t('一个 AI 直接完成；几个 AI 各做一份，你来比较；或者由一个负责，把工作分给其他几个，分工时会照顾各家剩余的额度。', 'One AI does it, several each do it and you compare, or one leads and hands parts to others, with an eye on how much of each plan is left.')],
    ['.quota', t('额度与账号', 'Usage and accounts'), t('这里显示各家额度用了多少。点开看详情，也可以添加、切换账号。', 'How much of each plan is used. Click for details, or to add and switch accounts.')],
    ['.helpb', t('随时可以再看', 'Whenever you need it'), t('点这里重看引导，或查看全部功能。第一次用到某个功能时，也会有一条提示。', 'Open the guide again here, or see everything there is. A hint comes up when you meet something for the first time.')],
  ];
  function tour(n = 0) {
    remember('tour'); // first, because going there draws the page
    if (n === 0) go('new');
    const list = steps(), last = n === list.length - 1, [at, title, text] = list[n];
    setTimeout(() => bubble(at, [h('h3', {}, title), h('p', {}, text), h('div', { className: 'gfoot' }, h('span', { className: 'dim g1' }, n ? `${n} / ${list.length - 1}` : ''),
      last ? '' : h('button', { type: 'button', className: 'btn q', onclick: close }, t('跳过', 'Skip')), n > 1 ? h('button', { type: 'button', className: 'btn', onclick: () => tour(n - 1) }, t('上一步', 'Back')) : '',
      h('button', { type: 'button', className: 'btn p', onclick: () => (last ? close() : tour(n + 1)) }, last ? t('开始使用', 'Start') : n ? t('下一步', 'Next') : t('看看', 'Show me')))], { dim: true }), n ? 0 : 60);
  }

  // ---------- hints ----------

  const hints = () => [
    ['crew', '.lanes2', t('这是团队的进度', 'This is how the team does'), t('每行一个 AI：什么时候在工作、现在在做什么。点一行，下面就是它的对话，可以直接跟它说话，负责人也会知道。', 'One line for each AI: when it works and what it does now. Click one to see its conversation below and talk to it. The lead gets to know what you say.')],
    ['ask', '.asks .ask', t('它需要你同意', 'It needs your consent'), t('看清楚再点。勾上左边的选项，同类的以后就不再问。', 'Read before you click. With the box on the left ticked, it does not ask again for the same kind.')],
    ['working', '.tn .rows', t('这是它的过程', 'This is what it does'), t('做过的各占一行，点开能看每一步。不用等它做完，随时可以在下面说话。', 'Each part takes one line, click it for the steps. You need not wait: say something below at any time.')],
    ['tab', '.ghost1.on', t('按 Tab 补全', 'Tab completes'), t('灰字是它猜你接下来要说的话。按 Tab 填进来，不会直接发送。', 'The grey text is a guess at what you may say next. Tab puts it in without sending it.')],
    ['apply', '.applyb', t('满意就采用', 'Apply what you like'), t('点“采用”，才会把结果写回你的文件夹。想先看改了什么，点旁边的“看改动”。', 'Only this writes the result into your folder. “See changes” next to it shows what is different.')],
    ['web', '.nav1', t('这是浏览器', 'This is a browser'), t('它做的网页可以直接在这里运行。也可以输入 localhost 的端口号，打开正在运行的网站。', 'Pages it makes run right here. Or enter the port of a site that runs on this computer.')],
  ];
  let last = 0;
  // hint is called whenever the page was drawn.
  function hint() {
    if (open || seen.has('off') || !seen.has('tour') || Date.now() - last < 6000 || document.hidden || document.querySelector('dialog[open], .menu:popover-open')) return;
    if (document.activeElement?.matches('textarea, input') && document.activeElement.value) return; // do not disturb
    const next = hints().find(([id, at]) => !seen.has(id) && find(at));
    if (!next) return;
    const [id, at, title, text] = next, back = document.activeElement;
    remember(id);
    bubble(at, [h('h3', {}, title), h('p', {}, text), h('div', { className: 'gfoot' }, h('button', { type: 'button', className: 'btn q', onclick: () => { remember('off'); close(); } }, t('不再提示', 'No more hints')), h('span', { className: 'g1' }), h('button', { type: 'button', className: 'btn p', onclick: close }, t('知道了', 'Got it')))], { onclose: () => { last = Date.now(); } });
    // A hint is no reason to take the cursor away.
    if (back?.matches?.('textarea, input, .ask, .ask *')) back.focus({ preventScroll: true }); else document.activeElement?.blur();
  }

  // ---------- everything there is ----------

  function overview() {
    const key = isMac ? '⌘' : 'Ctrl ';
    const list = [
      [t('开始', 'Start'), [
        ['one', t('一个 AI', 'One AI'), t('直接对话。中途可以换型号，或换另一家接着做。', 'Talk to it. Change the model on the way, or let another one take over.')],
        ['many', t('各做一份', 'Each on its own'), t('同一件事交给几个 AI，并排比较，挑一个采用。', 'Several do the same. Compare them side by side and apply one.')],
        ['team', t('团队协作', 'A team'), t('一个负责人分工、答疑、汇总，派活时照顾各家用量。分工先给你看。', 'A lead hands out the work with an eye on the usage of each plan, answers questions and puts it together. You see its plan first.')],
        ['plan', t('先出计划', 'Plan first'), t('只看不改，等你同意再动手。', 'It only looks, and starts when you approve.')]]],
      [t('工作时', 'While they work'), [
        ['github', t('加仓库', 'Add a repository'), t('一个对话可以改几个仓库。新对话里点“＋ 仓库”，或在右侧“仓库”面板里加。', 'A conversation can change several repositories. Click “+ Repository” in a new one, or add it under Files on the right.')],
        ['down', t('从 GitHub 下载', 'From GitHub'), t('电脑上没有的仓库，在选仓库的地方粘贴链接，或连接 GitHub 后从你的仓库里选。', 'Where you choose a repository, paste a link, or connect GitHub and choose from yours.')],
        ['chat', t('随时插话', 'Say something'), t('对负责人说，或点开某个帮手直接说。', 'To the lead, or to a helper when you open it.')],
        ['undo', t('回到这里', 'Go back here'), t('鼠标移到你说过的话上，点往回的箭头。对话和文件一起回到那句话之前，之后可以恢复。有团队时，还可以点“流程”时间轴上的圆点，让整个团队回到那一刻；或在帮手的会话里点重做的箭头，只让它重新做。', 'Point at something you said and click the arrow back. The conversation and the files are as before it, and you can undo that. With a team, the dots on the timeline under Flow bring everybody back to that moment, and the arrow to do it again in the conversation of a helper has only that one do its part again.')],
        ['help', t('/btw 顺便问', '/btw'), t('在输入框打 /，选 /btw。它一边干活一边回答，不打断，也不写进对话。', 'Type / and choose /btw. It answers beside its work, and the conversation does not change.')],
        ['gauge', t('上下文', 'Context'), t('小圆环是每个 AI 的上下文用了多少，指上去看数字。用 /compact 压缩，用 /autocompact 设定到多少时自动压缩。', 'The small ring shows how full the context of each AI is; point at it for the numbers. /compact summarizes it, and /autocompact sets when that happens by itself.')],
        ['at', t('打 @ 编排', 'Hand out with @'), t('写明谁做哪部分，提到的几个会组成团队。在对话里也能直接 @ 某个帮手。', 'Say who does which part, and those you name become a team. In a conversation it also reaches a helper directly.')],
        ['kept', t('批准', 'Permissions'), t('团队里先由负责人判断，有风险的才问你。在对话的 ⋯ 菜单里可以关掉。', 'In a team the lead decides, and what is risky comes to you. Switch it off in the ⋯ menu.')],
        ['flow', t('流程', 'Flow'), t('看谁在工作、谁在等谁。下方自动显示正在工作的帮手，点一个就固定在它那里。', 'Who works and who waits for whom. Below it follows whoever works; press one to stay with it.')]]],
      [t('看结果', 'See results'), [
        ['web', t('浏览器', 'Browser'), t('运行它做的网页，或打开 localhost 上的网站。', 'Run the pages it makes, or open a site on localhost.')],
        ['github', t('仓库', 'Files'), t('右侧的文件列表，改过的排在最前。点开先看文件本身，切到“改动”可以在任意一行写批注，一次发回去。', 'The files on the right, with the changed ones on top. A click shows the file; under “Changes” you can write notes on any line and send them back together.')],
        ['down', t('采用', 'Apply'), t('满意后写回你的文件夹。在那之前原文件不变。', 'Writes the result into your folder. Nothing changes there before.')]]],
      [t('整理和设置', 'Order and settings'), [
        ['pick', t('只看一个仓库', 'One repository only'), t('点列表上方的“全部对话”，选一个仓库或文件夹。', 'Click “All conversations” above the list and choose a repository or folder.')],
        ['gear', t('设置', 'Settings'), t('左下角。管理仓库和文件夹、手机看板、通知，以及数据存放的位置。', 'At the bottom left: repositories and folders, the dashboard, notifications, and where the data is.')],
        ['box', t('右键菜单', 'Right click'), t('重命名、置顶、归档、删除对话。', 'Rename, pin, archive or delete a conversation.')],
        ['bell', t('等你处理', 'Waiting for you'), t('左侧的铃铛。等你批准、回答和有新结果的对话都在这里，通知也在里面设置。', 'The bell on the left: conversations that need you or have new results, and the settings for notifications.')],
        ['gauge', t('额度与账号', 'Usage and accounts'), t('在左侧图标栏，或点左下角的数字。可以添加多个账号随时切换。', 'In the bar on the left, or click the numbers at the bottom. Add accounts and switch between them.')],
        ['sun', t('外观菜单', 'Appearance'), t('深浅色和语言。', 'Light and dark, and the language.')]]],
      [t('快捷键', 'Keys'), [
        ['', 'N', t('新对话', 'New conversation')], ['', key + 'K', t('查找对话或操作', 'Find a conversation or an action')], ['', 'Tab', t('收下灰字补全', 'Take over the grey text')], ['', 'Shift Enter', t('换行', 'New line')], ['', '1–9', t('回答提问时选第几项', 'Choose an answer')]]],
    ];
    dialog(t('全部功能', 'Everything there is'), [h('div', { className: 'gall' }, list.map(([title, items]) => h('section', {}, h('h3', {}, title), items.map(([ic, name, text]) => h('div', { className: 'gone' }, ic ? icon(ic) : h('kbd', {}, name), ic ? h('span', {}, h('b', {}, name), h('span', { className: 'dim' }, text)) : h('span', {}, text)))))),
      h('div', { className: 'ops' }, h('button', { type: 'button', className: 'btn', onclick: (e) => { e.currentTarget.closest('dialog').close(); tour(); } }, t('重看新手引导', 'See the tour again')), h('button', { type: 'button', className: 'btn', onclick: (e) => { for (const id of [...seen]) if (id !== 'tour') seen.delete(id); localStorage.hints = '["tour"]'; e.currentTarget.disabled = true; } }, t('重新显示提示', 'Show the hints again')))], '', null, 'wide');
  }

  setInterval(() => { if (state()) hint(); }, 2500); // the page may have nothing new to draw
  addEventListener('keydown', (e) => { if (open && e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); } }, true);
  // later is for those who know the page from before there was a guide.
  function later() { remember('tour'); toast(t('新增了使用引导和 @ 指定模型', 'New: a guide, and @ to choose who a message is for'), false, [t('看看', 'Show me'), () => tour()]); }
  return { tour, later, overview, hint, close, get first() { return !seen.has('tour') && !!state() && !state().preparing; } };
}
