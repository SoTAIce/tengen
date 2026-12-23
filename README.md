# Narwhal

把同一个任务交给 Claude Code、Codex 和 Antigravity，直接看它们的最终结果。普通文件夹和 Git 仓库都可以，每个 agent 都在自己的副本里工作，互不干扰。用 Go 编写，编译成一个自带 Web 界面的可执行文件。思路来自 [stablyai/orca](https://github.com/stablyai/orca)，代码独立编写。

## 开始使用

### Windows

从[发布页](https://github.com/SoTAIce/narwhal/releases)下载 `Narwhal-Windows.zip`，解压后双击 `Narwhal.exe`，会打开一个独立窗口。需要 Windows 10（1809）或更新版本，不用装 Go、Git、Node.js 或任何 agent 的 CLI：缺少的会在第一次使用时下载到 `%USERPROFILE%\.narwhal`，每样只装一次，所有文件夹共用；你自己装过的会直接使用。

关闭窗口时，如果还有 agent 在工作，会问你要不要让它们在后台继续。窗口由系统自带的 Edge 显示；没有 Edge 时用 Chrome 或默认浏览器。

自己编译：

```bash
GOOS=windows go build -ldflags "-s -w -H windowsgui" -o Narwhal/Narwhal.exe ./cmd/narwhal-desktop
```

```bash
GOOS=windows go build -ldflags "-s -w" -o Narwhal/bin/narwhal.exe ./cmd/narwhal
```

### macOS 和 Linux

需要 Go 1.26+ 和 git。不用预先安装 agent 的 CLI。

```bash
go install ./cmd/narwhal
```

```bash
narwhal
```

打开它打印的链接，点选一个文件夹，写下任务，选择 agent。

第一次用到某个 agent 时，Narwhal 会把它装进 `~/.narwhal/tools`（没有 Node.js 时一并下载并校验），不影响系统里的其他程序；已经装过的直接用你的。之后按页面里终端的提示登录，每家只需一次，用的是你自己的账号和额度。三家全装约占 1 GB。

## 能做什么

- **对话**：左边和 agent 对话，右边是它自己的命令行，两边是同一个会话，在哪边输入都行。命令行可以收起，也可以占满窗口。
- **看过程**：每次回答上方按时间列出它说了什么、读了哪些文件、跑了哪些命令、找了哪个帮手。团队协作时，右边的“流程”用时间线显示每个 AI 什么时候在工作、什么时候在等负责人回答，点进去能看它的完整对话和命令行。
- **选型号**：输入框里直接选用哪家的哪个具体型号，列表由各家 CLI 提供。也可以手输列表里没有的型号名。对话中途可以换型号，或换成另一家接着做，接手的会看到之前的对话和文件。它正在工作时，换型号的消息会排队，做完再发。
- **先出计划**：新对话里勾选“先出计划，我同意后再动手”，或在对话中点输入框里的“计划”。agent 只能查看，不能直接改文件，做完计划会停下。想调整就接着说；点“同意，开始做”后，它在同一个对话里动手，输入框里写的话会一起作为补充。
- **在对话里批准**：agent 要运行命令、改文件或问你问题时，对话里会显示它问的内容和选项按钮，点一下即可，也包括团队里的帮手。Narwhal 是从它的命令行画面上读出菜单，按下之前会再核对一次；内容显示不全时会提醒你去命令行里看。读不出来的，仍在命令行里回答。
- **额度与账号**：左下角显示各家额度用了多少，点开能看每个时段的用量和重置时间。Claude Code 和 Codex 可以添加多个账号并随时切换，已有的对话从下一条消息起用新账号，之前的内容都在。
- **不用文件夹**：可以只是聊聊。选了文件夹时，agent 在副本里工作，点“采用”才写回。
- **各做一份**：同一个任务交给几个 agent，对话、命令行、预览、改动都可以并排比较，一句话能发给全部。
- **团队协作**：由一个 agent 拆分任务、启动帮手、汇总结果，见“编排”。
- **子代理和委托**：默认允许 agent 建立自己的子代理，或把一部分交给另一家。会多用额度，可在开始前关掉。
- **预览和改动**：产出的文件可以预览、下载；在改动的任意一行写批注，一次发回给 agent。Git 仓库还可以提交、推送、用 `gh` 创建 PR。
- **总览**：按“需要处理 / 出错 / 工作中 / 已完成”分组，可开通知。`N` 新对话，`Ctrl K` 查找（光标在命令行里时用 `Ctrl Shift K`）。
- **恢复**：Narwhal 重启后，直接发消息就能接着原来的对话。

## 编排

新对话里点“团队协作”，再选负责人、可以找的帮手和各自的型号。

1. 负责人先提交分工，页面上会显示“等你确认分工”。你可以同意，也可以写下意见让它改。不想看就取消勾选。
2. 负责人启动帮手，最多同时 4 个。每个帮手在自己的副本里工作，互不覆盖，也不会碰到负责人的文件。
3. 帮手可以问负责人，负责人可以追问做完的帮手，对方记得之前的内容。
4. 负责人取回需要的文件，核对后给你一个最终答复。两边改了同一处时，由负责人解决冲突。

5. 某个帮手的部分很大时，它可以再找自己的帮手，最多 4 层，并负责汇总它们的结果。不想要就取消勾选“帮手可以再找帮手”，命令行里用 `--levels 1`。

采用时，整个团队的工作在 Git 历史里只留一个提交。每个帮手都会用掉它那一家的额度。整个任务最多启动 16 个帮手，同时工作的最多 8 个。

## 普通文件夹

不需要是 Git 仓库。macOS 和 Linux 上仍要装有 `git` 这个程序，Windows 上会自动下载。

- 每个任务开始时，Narwhal 记下文件夹当时的内容，agent 在副本里工作。点“采用到原文件夹”之前，原来的文件不会变；采用时，agent 删掉的文件也会从原文件夹删除。
- 任务进行时你可以照常改文件夹里的文件。如果你和 agent 改了同一处，采用会被拒绝，原文件保持不变。
- 记录存放在 `~/.narwhal/folders`，文件夹里不会多出 `.git`。从列表移除后记录会删掉，文件夹不受影响。
- 上限是 5 万个文件、1 GB，每个 agent 都会复制一份。不能直接添加整个用户目录，也不能添加里面还有 Git 仓库的文件夹。
- 不会复制 `node_modules`、`.venv`、`__pycache__`、系统生成的隐藏文件、空文件夹，以及文件夹里 `.gitignore` 排除的内容。

## 命令行

agent 自己也能调用这些命令。

```bash
narwhal new --agent claude:2,codex "给登录接口加上限流，并补上测试"
```

| 命令 | 作用 |
| --- | --- |
| `narwhal ps [--json]` | 列出 workspace 和 agent 状态 |
| `narwhal wait <terminal>...` | 等到这些 agent 都停下来 |
| `narwhal result <terminal>` | 最终回答 |
| `narwhal send <terminal> "..."` | 给 agent 发消息 |
| `narwhal logs <terminal>` | 最近的输出（纯文本） |
| `narwhal diff <workspace>` | 查看改动 |
| `narwhal rm [--force] <workspace>` | 移除 worktree |
| `narwhal new --lead claude --team codex,antigravity "..."` | 由一个 agent 负责，指挥其他。`--plan=false` 不用确认分工 |
| `narwhal team ...` | 给团队里的 agent 用：提交分工、启动帮手、等消息、追问、合并 |
| `narwhal delegate <agent> "..."` | 给 agent 用：把一部分交给另一家，等它的回答 |
| `narwhal install <agent>` | 提前安装 `claude`、`codex` 或 `antigravity` |
| `narwhal url` | 再次打印界面链接 |

ID 只需写出能区分的前几位。`narwhal new` 可加 `--subagents=false` 不提子代理，加 `--delegate=false` 不允许委托给其他模型。

## 配置

数据在 `~/.narwhal`，可用环境变量 `NARWHAL_HOME` 更改。在 `config.json` 里可以给内置 agent 加参数，或接入新的 agent：

```json
{
  "agents": {
    "claude": { "args": ["--model", "opus"] },
    "aider": { "name": "Aider", "command": "aider" }
  }
}
```

可用字段：`name`、`command`、`args`、`autoArgs`、`planArgs`（只做计划时代替 `autoArgs`）、`workArgs`（计划同意后恢复权限）、`promptArgs`、`sessionArgs`、`resumeArgs`、`modelArgs`、`models`（界面里建议的型号），其中 `{prompt}`、`{session}` 和 `{model}` 会被替换。没有 `promptArgs` 的 agent 不能在启动时带任务，需要打开后再输入。`autoArgs` 只在独立 worktree 里使用，见“安全”。改完需重启 Narwhal。

每个仓库可以在“设置”里填初始化脚本，例如 `cp "$NARWHAL_REPO_PATH/.env" . && npm install`。它会在新 worktree 里先于 agent 运行，失败则不启动 agent。

## 安全

- 默认只监听 `127.0.0.1`，所有接口都要令牌。**拿到令牌就等于能以你的身份执行命令**，不要分享链接。
- 从手机或其他机器访问，建议用 Tailscale 或 SSH 隧道。`--listen 0.0.0.0:7420` 是明文 HTTP，不要在公共网络使用。
- worktree 只隔离文件，不是沙箱；agent 仍有你的全部权限。
- 在独立 worktree 里，Claude Code 和 Antigravity 改文件不再逐次询问（`acceptEdits`、`accept-edits`），运行命令仍按各自的规则询问。Codex 用它自己的默认设置。想每次都问，把该 agent 的 `autoArgs` 设为 `[]`。
- **只添加你信任的仓库。** 三家第一次进入一个文件夹时都会询问是否信任，由你回答。Antigravity 会对每个新副本再问一次，所以你信任过一次之后，Narwhal 只在当次会话里替同一个文件夹的新副本带上这个信任。
- 计划阶段由各 CLI 自己的权限来限制：Claude Code 用计划模式，改文件要先问你；Codex 用只读沙箱，越界要先问你；Antigravity 用拒绝写入的规则。
- 委托本身不需要你批准，但被委托的 agent 仍按它自己的规则询问。
- 预览 agent 产出的网页时不会运行其中的脚本。

## 额度和账号是怎么来的

数字来自各 CLI 自己：Claude Code 的 `get_usage` 请求、Codex 的 `account/rateLimits/read`、`agy usage`。Narwhal 不读取你的登录凭据，也不会为此向模型发请求。页面打开时每 5 分钟更新一次。`get_usage` 是实验性接口，以后可能会变。

添加的账号各有一个配置文件夹，在 `~/.narwhal/accounts` 里，用 `CLAUDE_CONFIG_DIR` 或 `CODEX_HOME` 告诉 CLI。登录信息由 CLI 存在那里；对话记录、技能等用链接指向你原来的文件夹，设置文件在你改动后会复制过去。Antigravity 没有这样的变量，同一时间只能登录一个账号。

## 状态是怎么来的

agent 通过终端转义序列 OSC 7501（Program Status Protocol）汇报自己的状态，Narwhal 应答探测并解析。如果这些信号没有传到（旧版 Windows 的控制台可能会丢掉），就看标题和输出，再看会话记录里最后一个请求有没有回答：停下来却没有回答，就算在等你。其他 agent 按输出推测：有输出算工作中，安静 3 秒算完成，因此可能误判。

最终回答读自各 CLI 保存在本机的会话记录（`~/.claude`、`~/.codex`、`~/.gemini/antigravity-cli`），Narwhal 只读不改。这些格式没有公开承诺，CLI 大改版后可能需要跟着更新；读不到时仍可看终端。

## 委托是怎么做的

启动 Claude Code 和 Codex 时，Narwhal 用命令行参数给它们加一个本地 MCP 服务，里面的工具取决于它的角色：普通任务是 `delegate`，负责人是 `plan`、`start`、`wait`、`message`、`merge`，帮手是 `ask_lead`。Antigravity 只从设置文件读取 MCP 服务，为了不改你的设置，改用 `narwhal delegate` 和 `narwhal team` 命令，并用 `--settings` 只在当次会话里对这两条命令免去确认，你自己的权限规则仍然有效。它的对话 ID 由 `narwhal agy-state` 报告，这是它官方提供的窗口标题脚本接口。

可选的型号由各 CLI 自己列出（`agy models`、`codex debug models`，以及 Claude Code 启动时的回应），打开型号菜单时会更新。

## 代码结构

| 目录 | 内容 |
| --- | --- |
| `internal/status` | 终端流扫描与 OSC 7501 解析 |
| `cmd/narwhal-desktop` | Windows 桌面启动程序 |
| `internal/sys` | 各操作系统的差异 |
| `internal/term` | PTY 会话、回放、多屏共享，读取和回答画面上的菜单（用 [charmbracelet/x/vt](https://github.com/charmbracelet/x)，MIT） |
| `internal/gitx` | worktree、diff、提交与合并 |
| `internal/agent` | 各 agent 的启动参数 |
| `internal/tools` | 安装 agent CLI |
| `internal/result` | 从会话记录读取最终回答 |
| `internal/store` | JSON 状态文件 |
| `internal/server` | 后台服务、HTTP 与 WebSocket 接口 |
| `internal/cli` | 命令行 |
| `web` | 界面（原生 JS，无需构建），内含 [xterm.js](https://xtermjs.org)（MIT）和 [Codicons](https://github.com/microsoft/vscode-codicons) 图标（CC BY 4.0）。agent 的标志来自 Codicons，其余图标为自绘。深浅色默认跟随系统 |

```bash
go test -race ./...
```

## 许可证

[MIT](LICENSE)。所用开源组件的许可声明在 [THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt)。
