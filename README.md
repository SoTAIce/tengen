# Tengen 天元

让 Claude Code、Codex 和 Antigravity 在同一个窗口里替你干活：可以只用一个，可以让几个各做一份再比较，也可以让一个带着其他几个分工完成。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/team-dark.png">
  <img src="docs/images/team-light.png" alt="一个负责人把任务分给几个帮手，右上是每个 AI 的进度，帮手请求批准一条命令，卡片出现在负责人的对话里">
</picture>

<sub>截图里是测试数据。</sub>

- **先在副本里改**：每个 AI 都有自己的一份副本，你点“采用”才写回原来的文件夹。
- **不用先装一堆东西**：Git 和各家的命令行工具在第一次用到时自动下载，已经装过的直接用你的。
- **用你自己的账号**：直接运行各家官方的命令行工具，Tengen 没有自己的服务器，额度也是你自己的。

> [!NOTE]
> 还在早期阶段。测试用的是真实的命令行工具，但模型回答和 Windows 环境是模拟的，用真实账号登录和显示额度还没有完整验证。遇到问题请[提 issue](https://github.com/SoTAIce/tengen/issues)。

## 安装

### Windows

需要 Windows 10（1809）或更新版本。

1. 从[发布页](https://github.com/SoTAIce/tengen/releases)下载 `Tengen-Windows.zip`，解压整个文件夹。
2. 双击 `Tengen.exe`。程序没有数字签名，出现“Windows 已保护你的电脑”时，点“更多信息”，再点“仍要运行”。
3. 选一个文件夹，或者不选，直接写下你想做的事。第一次用到某个 AI 时会自动安装，再按提示登录，每家一次。

更新时先关掉 Tengen，用新文件夹覆盖旧的，对话和登录都会保留。这个程序以前叫 Narwhal，从旧版换过来时，先从托盘退出旧版再打开新的，之前的对话会自动接上。

### macOS 和 Linux

目前要自己编译，需要 Go 1.26 或更新版本，以及 git。

```bash
git clone https://github.com/SoTAIce/tengen
```

```bash
cd tengen && go install ./cmd/tengen
```

```bash
tengen
```

然后打开它打印的链接。提示找不到 `tengen` 时，把 `$(go env GOPATH)/bin` 加进 `PATH`。

三家的命令行工具全装约占 1 GB，都放在 `~/.tengen` 里，每样只装一次，所有文件夹共用。

## 三种用法

| | 适合 |
| --- | --- |
| **一个 AI** | 直接对话。中途可以换型号，或换另一家接着做，之前的对话和文件都在 |
| **各做一份** | 几个 AI 做同一件事，并排比较回答、预览和改动，采用最好的那份 |
| **团队协作** | 一个负责人拆分任务、启动帮手、汇总结果。按任务大小决定派几个人，你在一张小卡片上确认、换人或去掉 |

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/each-dark.png">
  <img src="docs/images/each-light.png" alt="Claude Code 和 Codex 对同一个问题的回答并排显示">
</picture>

## 功能

- **左侧只有对话**：等你处理的排在最前，后面写着属于哪个仓库。右侧面板看团队流程、仓库里的文件和命令行。
- **看得到过程**：它说了什么、做了哪几步、找了谁帮忙，都按时间列出来，做完后折成一行。
- **随时插话**：几个 AI 同时工作时，点开任何一个就能跟它说话，负责人也会知道。
- **插话和叫停**：负责人能给正在干活的帮手补充信息，或叫停不再需要的部分；你点停止，整个团队一起停。
- **`/btw` 顺便问**：不打断它的工作，问一句就答，也不进入对话。
- **回到之前**：鼠标移到你说过的任何一句话上，点往回的箭头，对话和文件一起回到那句话之前，还能再恢复回来。
- **整个团队退回**：右侧“流程”的时间轴上，帮手每次交回、负责人每次取回文件都有一个点，点它就让整个团队回到那一刻。确认前会列出谁的成果保留、谁重做、谁收起。
- **只重做一个帮手**：对哪个帮手的成果不满意，就在它的会话里点重做的箭头，可以写上这次要注意什么。其他帮手不受影响，之后也能恢复。
- **上下文看得见**：每个 AI 的上下文用了多少都有显示。`/compact` 压缩它，`/autocompact 200k` 设定到多少时自动压缩，写 `@帮手 /compact` 就只压缩那一个。
- **`/` 命令**：打 `/` 就列出能用的命令，跟着当前选的 AI 变，例如 `/goal` 做到完成为止、`/effort` 调思考深度、`/code-review` 检查改动。
- **卡住会提醒**：10 分钟没有新进展，或反复做同一步时，会标出来并通知你。额度用完也会直接写明。
- **按 Tab 补全**：输入框会猜你接下来要说什么。
- **先出计划**：只看不改，给出计划后停下来，等你同意再动手。
- **在对话里批准**：要运行命令或改文件时，对话里会出现它想做的事和“允许”“拒绝”。
- **选具体型号**：列表由各家的工具提供，也可以手动输入。
- **按难度选型号**：没有指定型号时，小活用轻量的，难的用强的，原因看得到。
- **看得到用量**：每次回答、每个帮手用了多少 token，团队还有合计。
- **额度与账号**：看各家用了多少、什么时候重置。Claude 和 Codex 可以添加多个账号并切换。
- **手机看板**：把额度、任务进度和用量推送到你自己搭的看板，在手机上看；和安卓 App 配对后，还能在手机上批准、回答、停止，以及和负责人说话，见[使用指南](docs/guide.md#手机看板)。
- **用 @ 分工**：直接写“`@Codex` 写后端，`@Antigravity` 查资料”，负责人照办。也可以让 AI 自己安排，它会照顾各家剩余的额度。
- **有事会叫你**：做完或要你处理时弹出 Windows 通知，关掉窗口、让它们在后台继续时也一样。
- **不丢信息**：每个帮手都拿到你的原话、统一的简报和别人的交接，知道的是同一件事。
- **隔天接得上**：每次采用结果，负责人写好的项目记录会自动保存，新对话会带上最近几条。
- **一个对话改几个仓库**：每个仓库各有一份副本，一起检查、一起采用，分别上传。
- **从 GitHub 直接拿**：粘贴链接，或连接账号后从自己的仓库里选，下载好就能开始。
- **管好 GitHub**：开始前告诉你有没有更新，采用后用一张卡片问你要不要上传；都是你点了才做，不会覆盖你的东西。
- **Tengen 自己跑检查**：不只听 AI 说通过了，结果显示在“采用”旁边；采用错了能一键撤销。
- **看过才算完成**：开工前写明怎样算完成，网页要在电脑和手机宽度下看过，才会写任务报告。
- **省掉大部分批准**：团队里先由负责人判断，有风险的才问你。
- **内置浏览器**：直接运行它做的网页，或打开 `localhost` 上的网站。
- **检查结果**：结果、检查和采用在一张卡片上。预览产出的文件，在改动的任意一行写批注，一次发回去。
- **支持 WSL2**：一键改在 WSL 里运行，用 Linux 的文件夹和命令。
- **普通文件夹也行**：不必是 Git 仓库。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/at-dark.png">
  <img src="docs/images/at-light.png" alt="新对话里用 @ 写明 Codex 和 Antigravity 各做哪部分，下面列出分工和各家已用的额度">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/approve-dark.png">
  <img src="docs/images/approve-light.png" alt="AI 想运行一条命令，对话里显示命令内容和允许、拒绝按钮">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/usage-dark.png">
  <img src="docs/images/usage-light.png" alt="额度与账号窗口，列出每个账号各时段的用量和重置时间">
</picture>

## 使用前请知道

- **只添加你信任的文件夹。** 副本只隔离文件，不是沙箱，AI 仍以你的身份运行。
- **不要分享 Tengen 的链接。** 里面有令牌，拿到它就等于能在你的电脑上执行命令。默认只有本机能访问。
- **多个 AI 会用掉更多额度。** 团队里的每个帮手都算它那一家的用量，一个任务最多启动 16 个。

更多说明见[安全](docs/guide.md#安全)。

## 文档

- [使用指南](docs/guide.md)：团队协作、普通文件夹、命令行、配置、安全
- [只读接口](docs/feed.md)：让你自己的看板等程序读取额度、token 用量和任务状态
- [工作原理和开发](docs/internals.md)：状态、批准、额度和委托是怎么实现的，代码结构，如何编译

## 致谢

思路来自 [stablyai/orca](https://github.com/stablyai/orca)，完成条件、任务先后和交接的做法参考了 [shareAI-lab/learn-claude-code](https://github.com/shareAI-lab/learn-claude-code)，代码独立编写。Tengen 是个人项目，与 Anthropic、OpenAI 和 Google 没有关系。

## 许可证

[MIT](LICENSE)。所用开源组件的许可声明在 [THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt)。
