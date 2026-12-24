# 只读接口

给你自己电脑上的其他程序用，例如看板：订阅额度还剩多少、每天用了多少 token、哪些任务在进行、什么时候需要你。只能读，不能让 Tengen 做任何事。

## 怎么连接

Tengen 运行时，数据目录里有一个 `feed.json`，退出时会删除：

```json
{ "version": 1, "url": "http://127.0.0.1:47100/feed/v1", "token": "…" }
```

数据目录依次是：环境变量 `TENGEN_HOME`、`~/.tengen`、`~/.narwhal`（改名前就在用的）。取第一个有 `feed.json` 的。没有这个文件，说明 Tengen 没在运行。端口可能变，所以连不上时要重新读这个文件，不要记住地址。异常退出时文件可能留下，连不上就当作没在运行。

每个请求都带上 `Authorization: Bearer <token>`。这个令牌只能读这里，不能用于 Tengen 的其他接口；反过来，`daemon.json` 里的令牌能操作 Tengen，**其他程序不要读它**，它在这里也不能用。

## 不会给出什么

你的消息、AI 的回答、命令、文件路径、邮箱都不在里面。任务和分工的名字通常取自你说的第一句话，所以默认也不给，加上 `?names=1` 才有。如果你的程序会把数据传到别处，请不要加，或只在本机用。`project` 是文件夹的名字，总是会给。

## `GET /feed/v1/state`

现在的全部情况。

```json
{
  "version": 1,
  "at": "2026-12-24T12:15:40Z",
  "last": 1798114532033,
  "plans": [
    { "agent": "codex", "name": "Codex", "at": "2026-12-24T12:13:02Z",
      "windows": [{ "minutes": 300, "used": 42, "resets": "2026-12-24T15:00:00Z" }] }
  ],
  "tokens": [{ "agent": "claude", "day": "2026-12-24", "in": 6560, "cached": 125000, "out": 3885 }],
  "tasks": [
    { "id": "62ae95fc", "project": "shop-api", "state": "working", "since": "2026-12-24T12:15:29Z",
      "agents": [
        { "id": "843e9af7", "role": "lead", "agent": "claude", "session": "8c6e83d2-…", "state": "waiting", "since": "…" },
        { "id": "f4fca1ec", "parent": "843e9af7", "role": "helper", "agent": "codex", "session": "01a2a7fa-…", "state": "working", "since": "…",
          "tokens": { "in": 8000, "cached": 28000, "out": 1284 } }
      ] }
  ]
}
```

- **plans**：正在使用的账号的额度。`used` 是已用的百分比，`minutes` 是窗口的长度（300 是 5 小时，10080 是一周），`resets` 是重置时间；只对部分模型有效的窗口带 `name`。`at` 是读到的时间，`stale` 表示上次没读成，数字是旧的。有人读接口时，大约每 5 分钟更新一次，Claude 每 10 分钟，读取失败后会隔得更久。
- **tokens**：最近 30 天，按这台电脑的日期。`in` 是新的输入，`cached` 是从缓存读的，`out` 是输出。**只包括 Tengen 列表里还在的对话**；删掉对话，数字会变小，不要当作账单。
- **tasks**：没有归档的任务，最近有变化的在前，最多 100 个。
  - 任务的 `state`：`working` 工作中、`needs_you` 在等你、`done` 做完了、`error` 出错、`stopped` 你停止了、`idle` 没有在做。
  - 每个 agent 还可能是 `waiting`：负责人在等帮手，或帮手在等负责人。
  - `role`：`lead` 负责人、`helper` 帮手、`single` 单独工作。
  - `needs`：`permission` 要批准、`question` 有问题、`plan` 要你同意分工、`signin` 要登录、`answer` 其他。
  - `session` 是 Claude Code、Codex 或 Antigravity 自己的会话 ID。如果你已经从它们那里收集数据，**用它去重**，不要把同一段对话算两次。刚开始时可能还没有。

## `GET /feed/v1/events?after=<id>&wait=<秒>`

某个事件之后发生的事，从早到晚：

```json
{ "version": 1, "last": 1798114540001, "events": [
  { "id": 1798114540001, "at": "2026-12-24T12:15:40Z", "kind": "needs_you", "needs": "plan", "task": "62ae95fc",
    "project": "shop-api", "terminal": "843e9af7", "role": "lead", "agent": "claude", "session": "8c6e83d2-…" }
] }
```

没有新事件时最多等 `wait` 秒（上限 55）再回答，所以不用频繁询问。

| `kind` | 含义 |
|---|---|
| `started` | 开始工作 |
| `needs_you` | 停下来等你 |
| `resumed` | 你处理完，继续了 |
| `done` | 做完了，并且安静了几秒 |
| `error`、`stopped` | 出错、你停止了 |
| `check_passed`、`check_failed` | Tengen 跑的检查 |
| `applied`、`undone` | 采用、撤销 |

带 `parent` 的是帮手的事件，其余是整个任务的。很短的状态变化可能不会成为事件，要准确的现状就读 `/state`。

第一次先读 `/state`，从它的 `last` 开始。只保留最近 500 个事件，Tengen 重启后不保留以前的；编号会一直变大，所以重启后可以接着用。如果收到的 `last` 比你的 `after` 小，说明电脑的时间调过，请重新从 `/state` 开始。

## 约定

`version` 是 1 时，上面的字段不会改名，也不会改变含义。以后可能增加字段、`state` 和 `kind`，遇到不认识的请忽略。
