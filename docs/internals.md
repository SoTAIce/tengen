# 工作原理和开发

[返回首页](../README.md) · [使用指南](guide.md)

## 状态是怎么来的

agent 通过终端转义序列 OSC 7501（Program Status Protocol）汇报自己的状态，Tengen 应答探测并解析。Claude Code 和 Antigravity 会先问终端是否支持，而 Windows 的控制台可能会丢掉这个回答，它们就不汇报了。Antigravity 用环境变量 `AGY_CLI_OSC7501=on` 直接打开；Claude Code 没有这样的开关，所以在它没有汇报时，从画面上认出带有按键说明的菜单，算作在等你。标题说它停下时，也要过 1 秒还没有菜单才算完成。其余的看标题和输出，再看会话记录里最后一个请求有没有回答：停下来却没有回答，就算在等你。其他 agent 按输出推测：有输出算工作中，安静 3 秒算完成，因此可能误判。

最终回答读自各 CLI 保存在本机的会话记录（`~/.claude`、`~/.codex`、`~/.gemini/antigravity-cli`），Tengen 只读不改。这些格式没有公开承诺，CLI 大改版后可能需要跟着更新；读不到时仍可看终端。

## 批准是怎么做的

各家的命令行工具用编号菜单询问你。Tengen 用终端模拟器跟踪它们的画面，从中读出问题和选项，显示成按钮。每次提问都有随机的一次性编号（`Session.stamp`）：同样的文字再问一次，编号也不同；回答过、画面上消失过，或 AI 报告过新状态，旧编号就作废，迟到的回答不会落到下一个问题上。确认分工时带上是哪一版（`Proposal.At`）。你点选后，它用方向键移到那一项，确认画面上问的仍是同一件事，再按回车；如果问题已经变了，就什么也不按。多选时逐项勾选，每一步都看画面确认；自己写的答案要先出现在画面上，才会提交。读不出来的提问仍在命令行里回答。

命令行只显示长命令的开头时，完整的命令取自会话记录：开头、隐藏的行数和 CLI 报告的内容都对得上，而且只有一条符合，才会显示出来；对不上就标明没有显示全。帮手要你批准时，卡片出现在负责人的会话里。

卡片上的说明来自对菜单文字的解析（`web/app.js` 的 `readMenu`）。认不出格式时显示原文，认出时也不会丢掉任何一行。

## 团队的共同信息

`internal/server/brief.go` 把用户的原话、负责人的简报和完成条件、分工、各人的交接拼成一份背景，附在每个帮手的任务后面，用 `brief` 工具随时能取最新的；太长时从中间省略，`after` 里的帮手则给出完整交接；工具取回的是全文，每次一段。负责人不带内容调用 `brief`，也能取回这些，所以上下文被压缩后还能接上。`start` 的 `after` 要求前面的帮手已经完成并合并。负责人停下 1.5 秒后，`checkEnd` 检查有没有没取回的文件、没看过的页面，有就退回一次，没有才通知用户。没取回的文件按 Git 的共同祖先和上次合并的提交来算（`gitx.Pending`），所以合并后又改的也算；页面是否看过，看的是内容有没有变。没读的消息和没交差的帮手记在 `state.json` 里，重启后仍在。换负责人时（`handOver`），新的终端接过分工、简报、过程和全部帮手。`look` 工具（`internal/look`）用浏览器的开发者协议截图，不带窗口，用一次性的配置文件夹；`TENGEN_BROWSER` 可以指定浏览器。打开网页不需要用户批准，所以用 `--host-resolver-rules` 挡住本机和几个公共库以外的地址，免得网页把 agent 读到的内容带出去。

## 更新和上传

`internal/gitx/sync.go` 和 `internal/server/sync.go`。检查只执行 `fetch`，不动分支和文件；同一个仓库一分钟内最多自动检查一次，限时 1 分钟，不拿 `repoMu`，也不会弹登录窗口。`Forward` 只快进：先查没提交的修改、做到一半的合并、子模块和 `filter=`，再用 `merge --ff-only --no-overwrite-ignore`，后一个参数很重要，Git 默认会直接覆盖被忽略的文件，例如 `.env`。中途失败时，只还原内容和新版完全相同的文件，其他的当作是用户刚写的。两边历史不同但本地没有任何新内容时（`nothingNew`，例如在 GitHub 上用了 Squash），算作“有更新”，用 `checkout -B` 对齐。检查时顺带更新 `tengen/*` 分支并去掉已删除的，所以“已放到新分支”不会过时。

上传带着用户看到的那个提交（`head`），内容变了就不传；传之前再检查一次远端，分支已改名（`gone`）就停下。

agent 不能上传靠的是 `gitx.Guard`：启动时写一份 Git 设置，用 `GIT_CONFIG_SYSTEM` 交给它，里面先引入电脑原有的系统设置，再用 `pushInsteadOf` 把这个仓库的远端和网络地址改成一个不存在的协议。读取和更新不受影响，项目自己的测试往临时目录或本机地址推送也照常。用户在命令行标签里开的终端没有这个限制。MinGit 带有 Git Credential Manager 但没有启用，所以没设置过 `credential.helper` 时，联网的命令会带上它（`signIn`）。错误归成几个代码（`SyncError`），文字在 `web/app.js` 的 `syncWords`，里面不用 Git 的术语。远端地址里的口令在读取时就去掉。

## 下载仓库和 GitHub 账号

`internal/gitx/clone.go`、`internal/server/clone.go` 和 `internal/server/github.go`。`ParseAddress` 把粘贴的东西变成地址，只接受 `https`、`http`、`ssh` 和 `git@` 的写法，去掉里面的口令；`Key` 让同一个仓库的不同写法相等。`Clone` 先下载到目标旁边的 `.tengen-download-*`，全部完成才改名，所以中断后不会留下半个仓库；进度从 `git clone --progress` 的输出里读。下载用 `h.checks` 这个 context，程序退出时一起取消并清理。`beside` 只看下载位置和已添加仓库的上一级，直接读 `.git/config`，不为每个文件夹启动 git。

第一次下载不允许弹登录窗口，因为名字写错的仓库在没登录时，和私有仓库的回答一样；用户点“登录并下载”才带 `ask`。

账号的登录来自 `git credential fill`，成功后 `approve`，GitHub 回答 401 时 `reject`，和 git 自己的做法相同。它只在内存里停留到名单读完，不进状态、日志和 `repos.json`；请求不跟随跳转。代理先看环境变量，再看 git 的 `http.proxy`。`repos.json` 里只有下载位置、是否连接和账号名。测试用 `TENGEN_GITHUB_API` 换掉接口地址，只接受 `http://127.0.0.1`。

## 几个仓库

`internal/server/repos.go`。对话的工作区还是一个，agent 在那里运行；其他每个仓库另有一个工作区，`With` 指向它，没有 agent，但检查、采用、撤销、上传和批注都和普通工作区一样，所以这些代码不用知道有几个仓库。`places` 列出一个对话的全部工作区。

启动 agent 时用 `--add-dir` 给它其他文件夹；Codex 恢复对话时不接受这个参数，改用 `sandbox_workspace_write.writable_roots`。终端记下启动时有哪些文件夹（`Dirs`），和现在的不一样，就在下一条消息时带着消息重新打开。帮手的副本挂在它那个仓库的工作区下面，所以合并时文件回到对的地方。`AcceptAll` 先检查全部再动手，同一次采用的时间相同，撤销靠它找出要一起撤的。`Sync.Of` 是还没上传的提交来自哪些工作区。

## 界面

`web/app.js`，没有框架：状态一变就整个重画，`paint` 和 `keep` 只替换真的变了的部分。顶栏由三段组成：左边是侧栏开关和名字，中间的 `head` 由各个页面自己填，右边是窗口按钮；空着的地方用来拖动窗口。`view` 记下正在看什么：一个 AI 时右侧是 `panel`，团队时是 `part`；窗口窄于 820 像素时，右侧面板盖住对话（`over`）。负责人的命令行、文件和浏览器是同一个元素，在团队里移到流程下面。`Files` 是“仓库”面板，全部文件来自 `/files` 接口，改动来自 `/diff`。`settings` 是设置窗口，每一栏第一次打开时才建立。

## 分工

`internal/server/plan.go`。人数的规则写在给负责人的说明里（`internal/agent/team.go` 的 `sizeZH`）。`plan` 工具的 `parts` 每行一个帮手，用 `::` 隔开各项，这样 MCP 和 shell 命令都能用同一种写法。提交的内容放在 `Proposal`，用户改过并同意后追加到 `Parts`，编号一直不变；`start` 只能按编号启动 `Parts` 里还没有人做的部分，agent 和型号以同意的为准，失败的可以重来。因此取消“先看分工”时，程序不限制人数，只有总上限。

## 只读接口

`internal/server/feed.go`，对外的约定写在 [feed.md](feed.md)。它有自己的令牌（`feed-token`）和自己的地址文件（`feed.json`），与能操作一切的 `daemon.json` 分开。`watchFeed` 把前后两次状态相比得出事件，启动时已有的状态不算事件；“做完”要静止 4 秒才算，因为负责人可能被退回，也可能被帮手叫醒。事件只在内存里，编号取自时间，所以重启后仍然变大。

## 手机看板

把额度、对话进度和 token 用量推送到用户自己的 [ai-dashboard](https://github.com/SoTAIce/ai-dashboard)。它只读内存里已有的额度和各 CLI 的会话记录，从不为此去问额度。所有内容由一个 goroutine 发送，发送时不拿 Hub 的锁，连不上时等 5 秒，逐次加倍，最长 5 分钟。

- `internal/server/push.go`：设置（`~/.tengen/push.json`，口令不经接口返回）、网络、重试。它有自己的 `http.Client`：不走代理，不读环境变量，不跟随跳转。每分钟至少发一次，没有内容也发，看板靠它知道电脑还在。
- `pushcards.go`：每个顶层对话是一张卡片，帮手要用户处理的事显示在负责人的卡片上。`follow` 记下每张卡片现在该是什么样，`dueEvents` 和看板已经知道的相比，得出要发的事件。所以断网时不用排队，恢复后只补现在的状态。同一个问题每 5 分钟重发一次，不让看板超时；换了问题才先发“继续”再发提问，手机才会再响。做完只发一次。每个事件还带一份 `tengen`：几个帮手、各是哪家、状态，检查和采用的结果，以及全队的 token；只有这些变了而状态没变时，发 `TeamUpdate`，看板收到后不改状态，也不提醒。
- `pushplans.go`：额度走 `/api/batch`，这样看板能按 `sentAt` 换算两边的时钟；每次读到的数字只发一次，不然旧数字看着像新的。看板不收 10 分钟以前的数字，所以刚开启时可能要等下一次读取。用量按看板自己的采集脚本的算法汇总，发到 `/api/usage`。

看板自带的采集脚本装在 Claude Code 和 Antigravity 的 hooks 里，所以在 Tengen 启动的 agent 里也会运行。推送开着时，Tengen 在数据目录写一个 `dashboard.json`（只有看板地址，没有口令），并给 agent 设环境变量 `TENGEN_AGENT`；脚本看到两者都对得上就不再上报。用户在 Tengen 的终端里手动启动的 CLI 没有这个变量，照常由脚本上报。

`TENGEN_DASHBOARD=<server.mjs 的路径> go test -run TestRealDashboard ./internal/server` 会启动真正的看板来核对，需要 Node.js。没有设置时跳过。

## 检查和撤销

`internal/server/check.go`。检查命令用和初始化脚本相同的 shell 在副本里运行，结果连同当时的文件状态（`gitx.Tree`，包括没跟踪的文件）记在 workspace 上，状态没变就用上次的结果。失败时在对话里发一条单行消息，每个要求最多一次，一小时内最多三次。退出码 126 和 127 说明缺程序，不退回给 AI。

提交的标题在 `internal/server/title.go`：用户起的对话名（`Named`，只用于第一次采用）、负责人用 `record` 写的 `title`、这次要求里说要做什么的那一句，都没有时才用对话名；口令和网址不会被挑中。采用时记下基准分支前后的提交。撤销（`gitx.Undo`）在临时的 worktree 里把“从后到前”的差异三方合并到最新状态，没有冲突才快进到原来的文件夹；然后让副本接到撤销后的提交上，所以改动会重新显示为没采用。采用前会查一遍被忽略的同名文件（`covers`），因为 Git 会不声不响地盖掉它们；中途失败时用 `putBack` 还原。

“一律先问我的命令”在三处起作用：`consider` 里直接归用户；Claude Code 用 `--settings` 里的 `permissions.ask` 规则，它优先于允许规则；其余写进任务开头的说明。

## 项目记录

`internal/server/record.go`。负责人用 `record` 工具写好自己那一条，采用结果时追加到 `~/.tengen/projects/<项目>/record.md`，完整报告放在旁边的 `reports` 里。没有这一条时，从对话里摘录。新对话启动时，最近几条附在用户的话后面，`agent.WithoutNote` 再把它从界面上去掉。它不放在项目里：那样会混进成品，几个副本同时改也会冲突。

## 你对帮手说的话

消息直接输入到帮手的命令行里。引擎记下它，等会话记录里出现这句话才算读到；帮手先答完、还没读到时，会多等它一轮，不会提前结束。负责人在下一次 `wait` 时得到同样的内容；它已经停下时，会用一条新的请求叫醒它，之前的答复保持不变。

## 回到之前

`internal/server/rewind.go` 和 `marks.go`。每次把用户的话交给 CLI 之前，先用临时索引把副本（包括没提交的文件）存成一个提交，由 `refs/tengen/` 下的引用保住，不碰用户的暂存区和分支；记录在 `marks/<对话>.json`。10 秒内存不完就放弃，那句话只能退对话。

退回时先准备好新的会话，成功了才动文件，任何一步失败都不留下改动：Claude Code 把会话记录截到那句话之前，写成一份新 ID 的记录；Codex 用 `codex app-server` 的 `thread/fork`；Antigravity 没有接口，所以打开它的命令行，先 `/fork`，再在它的退回菜单里逐条核对着往上移，对不上就停。原来的会话和文件都留着，恢复就是把两边换回来。退到第一句话之前时，下一句开一个新会话。CLI 不支持或记录对不上时，可以改用文字接上，做法和换另一家接手一样。

进行到一半时程序被关掉，下次启动会按 `.json.going` 复原。

### 整个团队退回

`internal/server/teamback.go`。顶层负责人的帮手交回结果，或它的文件没有冲突地合并之后，也存一次负责人的文件，并记下当时整队的情况：谁做到哪一轮、有没有在干活、还没读的消息、负责人这一轮的要求，以及你在这一轮里说过的话。你每次说话之前同样记下整队。记录在 `marks/<对话>.json`，日志里对应的那一行带着它的 ID。

退回时先算出每个帮手的去向，再为需要的会话分叉，全部准备好才动文件，做法和退回一个对话一样：

- 已经交回的，会话截到当时，副本换成当时的文件；
- 正在做的，按“重做”的办法从那件活的开头开始；
- 之后才启动的，连同副本放到架子上。那时还在、后来因为重做而收起的下级帮手，会从那个架子上借回来。

负责人的会话分叉到那一轮之前，再把原来的要求发给它，附上当时的进展，并说明不要重复派活。它之后第一次用同一个名字找帮手会被拒绝一次，提醒它那件活已经有人做了。

架子上记着每个会话当时的结尾，因为同一个会话之后可能还会继续；恢复时有多出来的部分，就先分叉再接回。没有哪个对话还需要的标记和副本，才会删掉。

### 只重做一个帮手

`internal/server/redo.go`。帮手每接一件活之前也存一次，以它自己的副本为单位。重做时，它的副本回到那时，第一件活用新会话，之后的活分出那句话之前的会话，再把同一个要求发给它，附上用户这次写的话，以及上次做的时候负责人和用户说过的话。正在干活的先停下，但仍算在干活，所以负责人的 `wait` 不会误以为没有人了。

负责人每次合并，都记下合并前后的提交。要重做的成果如果已经合并，就在临时副本里从负责人现在的文件中反向取出，确定没有冲突才更新它的文件。有冲突，或者找不到负责人解决冲突后的提交时，负责人的文件不动，帮手的副本换成负责人现在的内容，在上面重改。

负责人会得到通知：哪一件重做了、旧的答复不算数、文件是已经取出还是还在、哪些帮手是在旧成果上开工的。重做期间它自己又找的帮手一起收起，副本留到不能再恢复为止。恢复就是把两边换回来，负责人那里的文件也跟着换。

## 顺便问和压缩上下文

`internal/server/aside.go`。Claude Code 和 Antigravity 的 `/btw` 答案不写进会话记录，只显示在画面上，所以 `internal/term/aside.go` 从画面读出来，放不下时临时把行数调高，读完按 Esc 关掉；只有确认画面上是这个答案才按，否则会停掉工作。Codex 的 `/side` 会占住之后的输入，因此改用 `codex exec fork --ephemeral`，只读、不留记录。

上下文用量取自会话记录里最后一次请求（Claude Code、Codex）和状态上报（Antigravity）。压缩就是输入各家自己的 `/compact`：正在工作的先按 Esc 停下，等记录里出现压缩完成，再让它接着做。这段时间状态会短暂变成空闲，引擎不把它当作做完。自动压缩的上限和思考深度都在启动时用参数传入，所以改了以后，空着的会先停下，下一条消息再用新的设定打开。

各家自己的命令（`web/app.js` 的 `ownOrders`）原样输入。Codex 会把启动参数里的命令当成普通的话，所以它没在运行时，先打开再输入。换给另一家时，之前的对话要一起交接，命令放在里面不起作用，改用意思相同的一句话。Claude Code 把命令记成 `<command-name>`，Codex 的 `/review` 在记录里没有开始标记，`internal/result` 把它们都认作一轮；退回到 `/review` 之前时，改用它前一轮的结尾来分叉。

`internal/server/stuck.go` 每分钟看一次正在工作的会话记录有没有变化；在等帮手、等回答或有子代理时不算。

## 谁来批准

帮手停在批准菜单上时，`internal/server/approve.go` 从菜单里读出命令，并和 CLI 报告的命令核对，再由 `judge.go` 分成三档：只读的直接选“允许这一次”；可能伤到副本以外的留给用户；其余的作为消息交给负责人，由它用 `decide` 工具回答。读不准、显示不全、超时的都归用户。只读的命令按允许清单判断，危险的词只是一份清单，绕得过去，所以清单以外的都要由负责人看过。只有整个团队的负责人能决定，帮手的帮手要批准时由用户决定。

## 网页和 WSL

副本里的网页由另一个只听本机的服务提供，地址是 `http://<随机串>.localhost:<端口>`，和界面不同源。Windows 桌面程序把 `bin/tengen-linux` 放进 WSL 的 `~/.tengen/app`，在那里启动，再显示它的页面。

## 通知

窗口开着时由页面决定要不要通知，因为只有它知道用户在看哪个对话；它把内容发给 `Tengen.exe`，由 `cmd/tengen-desktop/toast_windows.go` 直接调用 Windows Runtime 显示，用不了时退回托盘图标的提示。点通知时，Windows 用 `tengen:open/<终端>` 链接启动 `Tengen.exe`，它再转告已经在运行的那一个。窗口关掉后，`Tengen.exe` 每两秒问一次 `GET /api/news`。

## 输入预测

Claude Code 把预测的下一句用暗色写在自己的输入框里，Tengen 从画面上读出来。

## 额度和账号是怎么来的

数字来自各 CLI 自己：Claude Code 的 `get_usage` 请求、Codex 的 `account/rateLimits/read`、`agy usage`。Tengen 不读取你的登录凭据，也不会为此向模型发请求。`get_usage` 是实验性接口，以后可能会变。

问得太勤，服务商会拒绝回答，所以所有读取都过同一道关（`internal/agent/limit.go`）：页面开着、有程序在读只读接口、开始任务或启动帮手时，Codex 和 Antigravity 至少隔 5 分钟，Claude 至少隔 10 分钟；只有手机看板开着时，三家都隔 10 分钟；没有人看就不读。打开额度窗口或点更新时，Claude 至少隔 60 秒，其他 15 秒。读取失败后，这个账号停 10、20、40、60 分钟再读，手动更新也不例外，成功后重新计。刚登录或退出的账号会立刻读一次。数字、读取时间和要停到什么时候都记在 `~/.tengen/usage.json`，重启后接着用。没读到时保留旧数字。Claude 有时回答成功却不带数字，这个账号以前有过数字的，也算失败。

token 数来自别处（`internal/result/tokens.go`）：Claude Code 的会话记录里每条消息都带用量，同一条消息会写好几行，只算一次，子代理的记录在旁边的 `subagents` 里；Codex 记的是累计数，取两次之差；Antigravity 的记录里没有，但它每次请求后都会把用量连同状态报告给 `tengen agy-state`，由引擎记进 `~/.tengen/tokens`。

添加的账号各有一个配置文件夹，在 `~/.tengen/accounts` 里，用 `CLAUDE_CONFIG_DIR` 或 `CODEX_HOME` 告诉 CLI。登录信息由 CLI 存在那里；对话记录、技能等用链接指向你原来的文件夹，设置文件在你改动后会复制过去。Antigravity 没有这样的变量，同一时间只能登录一个账号。

## 手机上看完整内容并回应

`internal/server/remote.go`（收发）、`remotecrypt.go`（配对和加密）、`remoteitems.go`（给手机看什么、能做什么）、`remoterisk.go`（哪些命令只能在电脑上允许）、`remoteact.go`（核对并执行）。另一半在 ai-dashboard：`server/relay.mjs` 转交，App 里的 `RemoteCrypto.java`、`RemoteSession.java`。两边的加密用 `testdata/remote.json` 里的同一组数据核对，改了协议要用 `TENGEN_WRITE=1 go test -run TestRemoteVectors ./internal/server` 重新生成，并复制到 ai-dashboard 的 `test/remote-vectors.json`。

配对有四步：电脑给出公钥（offer），手机给出自己公钥和随机数的摘要（join），电脑给出随机数（nonce），手机公开摘要里的内容（reveal）。每一步都用二维码里的 32 字节随机数签名。双方先承诺、后公开，所以拿到二维码的人也没法试出一样的 6 位数字。密钥由 P-256 交换的结果和二维码里的随机数经 HKDF-SHA256 得出，两个方向各一把，存在 `~/.tengen/remote.json`。

消息用 AES-256-GCM 加密，nonce 每次取 12 字节随机数；附加数据绑定协议版本、配对编号、方向和序号。序号只增不减，先在文件里占一段再用，重启后不会重复。电脑每 2 分钟换一次随机的标记（`mark`），手机的消息要带最近两个之一；电脑休眠超过 4 分钟后，之前的全部作废。

电脑用长轮询取消息，不开端口、不走系统代理、不跟随跳转，`http://` 和 `https://` 都可以，口令只放请求头。手机每 30 秒说一次“在看”，75 秒没听到就不再上传内容。太长的内容会截断并标上“没有显示完整”。

手机还有一把签名用的 P-256 密钥，由安卓系统密钥库保管，验证指纹或锁屏密码后 10 分钟内才能用；公钥在配对时给电脑，并算进 6 位数字。手机的每个回应都带自己的编号、当前的标记、要做的事，以及所看内容原文的摘要。电脑依次核对：能解密且序号更新；这个编号没有做过；标记没有过期；这件事还在等；摘要和电脑上现在的一样；这一类允许在手机上做。除了拒绝和停止，还要核对签名。都通过才执行，回应一个接一个地做。结果随下一次状态发回，同一个编号再发一次只会再得到同样的结果。

手机打开一个对话时，`remotetalk.go` 把它最近 10 轮整理成一份，随状态一起加密发出；离开后就不再发。看板服务器只保留最新的一条，所以每次都是完整的一份，不是增量，断线也不会缺。它和等你处理的事加起来受 256 KB 的上限约束。手机发来的话走和电脑上一样的 `Say`、`TellHelper`；同意计划时要带上所看计划的摘要，计划变了就不执行。

规则按文字判断，不能当作隔离：真正的边界是 CLI 自己的权限和这里的“认不准就回电脑”。

## 委托是怎么做的

启动 Claude Code 和 Codex 时，Tengen 用命令行参数给它们加一个本地 MCP 服务，里面的工具取决于它的角色：普通任务是 `delegate`，负责人是 `plan`、`brief`、`start`、`wait`、`message`、`merge`、`look`、`record` 等，帮手是 `ask_lead`、`brief` 和 `look`。Antigravity 只从设置文件读取 MCP 服务，为了不改你的设置，改用 `tengen delegate` 和 `tengen team` 命令，并用 `--settings` 只在当次会话里对这两条命令免去确认，你自己的权限规则仍然有效。它的对话 ID 由 `tengen agy-state` 报告，这是它官方提供的窗口标题脚本接口。

可选的型号由各 CLI 自己列出（`agy models`、`codex debug models`，以及 Claude Code 启动时的回应），打开型号菜单时会更新。默认型号只用来显示：Claude Code 看它自己列出的默认项和设置文件，Codex 问 `app-server` 的 `config/read` 与 `model/list`，Antigravity 只知道你用 `/model` 选过的。没选型号时，启动命令里不会带上型号。

负责人按难度选型号时，能选哪些由 `internal/agent/choices.go` 决定：Claude Code 和 Codex 的型号列表里带有用途说明，Claude Code 还有价格，这些原样交给负责人；去掉比默认贵的、上一代的和没有说明的。它写进 `start` 工具的说明里，`message` 也能换型号，用于返工。

## 代码结构

| 目录 | 内容 |
| --- | --- |
| `internal/status` | 终端流扫描与 OSC 7501 解析 |
| `cmd/tengen-desktop` | Windows 桌面程序：启动引擎，用 [go-webview2](https://github.com/wailsapp/go-webview2)（MIT）显示无边框窗口 |
| `internal/sys` | 各操作系统的差异 |
| `internal/term` | PTY 会话、回放、多屏共享，读取和回答画面上的菜单（用 [charmbracelet/x/vt](https://github.com/charmbracelet/x)，MIT） |
| `internal/gitx` | worktree、diff、提交与合并 |
| `internal/agent` | 各 agent 的启动参数 |
| `internal/look` | 在后台打开网页并截图 |
| `internal/tools` | 安装 agent CLI |
| `internal/move` | 把数据移到别的磁盘 |
| `internal/result` | 从会话记录读取最终回答 |
| `internal/store` | JSON 状态文件 |
| `internal/server` | 后台服务、HTTP 与 WebSocket 接口 |
| `internal/cli` | 命令行 |
| `web` | 界面（原生 JS，无需构建；`dom.js` 负责只更新变化的部分），内含 [xterm.js](https://xtermjs.org)（MIT）和 [Codicons](https://github.com/microsoft/vscode-codicons) 图标（CC BY 4.0）。agent 的标志来自 Codicons，其余图标为自绘。深浅色默认跟随系统 |

## 编译和测试

命令行和网页界面：

```bash
go install ./cmd/tengen
```

Windows 桌面版由三个程序组成，`tengen-linux` 给 WSL 用，`tengen.exe` 要放在 `Tengen.exe` 旁边的 `bin` 文件夹里：

```bash
GOOS=windows go build -ldflags "-s -w -H windowsgui" -o Tengen/Tengen.exe ./cmd/tengen-desktop
```

```bash
GOOS=windows go build -ldflags "-s -w" -o Tengen/bin/tengen.exe ./cmd/tengen
```

```bash
GOOS=linux CGO_ENABLED=0 go build -ldflags "-s -w" -o Tengen/bin/tengen-linux ./cmd/tengen
```

测试：

```bash
go test -race ./...
```
