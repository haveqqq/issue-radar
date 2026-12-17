# issue-radar

> **已并入 [pr-sync](https://github.com/haveqqq/pr-sync)。** 扫描能力现在就是
> `pr-sync discover`，网页面板成为 `pr-sync ui` 里的 discover 页签。本仓库的 tag
> 与 release 原样保留（`v0.1.0` 仍是最新发布），不再增加新功能；是否 archive
> 由主人决定，因此没有改动任何仓库设置。以下内容记录已冻结的 v0.1.0 行为，仅供
> 查阅。

[English](README.md) | 简体中文

迁移只是改名，不是重写——参数名、`repos.txt` 格式与 JSON 字段名都没变：

| issue-radar | pr-sync |
|-------------|---------|
| `issue-radar scan --repos FILE ...` | `pr-sync discover --repos FILE ...` |
| `issue-radar scan --json` | `pr-sync discover --json` |
| `issue-radar ui --repos FILE` | `pr-sync ui --repos FILE` |
| `GET /api/report` | `GET /api/discover` |
| `POST /api/refresh` | `GET /api/discover?refresh=1` |

扫一批关注的 GitHub 仓库，找出「值得接的 issue」。

每天人工做的那套流程——`gh issue list` → 看有没有被 `/claim` 认领 → 看 timeline 有没有联动 PR → 看维护者近 30 天合并了多少 PR → 挑出能做的——现在一条命令出结果。

- Go 1.22+，**只用标准库**，单二进制。
- 复用本机已登录的 `gh`（`gh auth login`），不自己处理 token。
- 全程只读：只调用 `gh issue list` / `gh api` 的查询接口。

## 安装

```sh
go build -o dist/issue-radar.exe ./cmd/issue-radar
```

前置条件：Go 1.22+、已登录的 GitHub CLI（`gh auth login`）。`go.mod` 无第三方依赖。

## 快速开始

```sh
cp repos.txt.example repos.txt      # 改成你关注的仓库
./dist/issue-radar.exe scan --repos repos.txt
./dist/issue-radar.exe ui           # 只读面板：http://127.0.0.1:8789
```

真实运行输出（2026-12-16，`cli/cli`，`--limit 8`；标题和标签由表格自身截断）：

```
REPO#NUM       AGE   COMMENTS  MERGED30  LABELS                  TITLE                                     REASON
cli/cli#14949  40d   1         70        bug,priority-3,gh-ext…  extension install: ad-hoc re-signing of…  unclaimed; no linked PR; 70 merged PRs in 30d; updated 2h ago
cli/cli#14967  39d   2         70        enhancement,gh-auth,s…  Allow a shorter Refresh Token inactiviy…  unclaimed; no linked PR; 70 merged PRs in 30d; updated 2h ago
cli/cli#15354  22h   1         70        bug,priority-3,gh-rep…  Survey Select prompt leaves duplicated …  unclaimed; no linked PR; 70 merged PRs in 30d; updated 14h ago
cli/cli#15350  1d    1         70        bug,priority-3,gh-aut…  GH_CONFIG_DIR still authenticates with …  unclaimed; no linked PR; 70 merged PRs in 30d; updated 14h ago
cli/cli#14968  39d   2         70        enhancement,gh-auth,s…  Allow requesting a shorter Access Token…  unclaimed; no linked PR; 70 merged PRs in 30d; updated 1d ago

5 actionable, 3 skipped, 0 unverified issues, 0 unverified repos · 1 repo scanned
```

## 用法

```
issue-radar scan [--repos FILE] [--label L1,L2] [--limit N] [--json] [--no-color]
issue-radar ui   [--port 8789] [--host 127.0.0.1] [--repos FILE] [--label L1,L2] [--limit N]
```

| 参数 | 默认 | 说明 |
|------|------|------|
| `--repos FILE` | `repos.txt` | 仓库清单文件 |
| `--label LIST` | 无（全部开放 issue） | 逗号分隔，可重复。issue 带其中**任意一个**标签即匹配（OR），不是必须全有 |
| `--limit N` | `30` | 每个仓库最多检查 N 个「最近更新」的开放 issue |
| `--json` | 关 | 输出结构化 JSON（代替表格） |
| `--no-color` | 关 | 关闭 ANSI 颜色（`NO_COLOR` 环境变量同样生效） |

仓库清单格式（`repos.txt`）：一行一个 `owner/name`；`#` 之后是注释；空行和重复项（忽略大小写）会被跳过；格式不合法的行会报行号并以退出码 1 结束。

```
# issue-radar watched repositories
cli/cli
ohmyzsh/ohmyzsh   # 行内注释也可以
```

`--label` 的过滤方式：按每个标签分别执行 `gh issue list --label <L>`，再按 issue 号去重合并、按 `updatedAt` 降序取前 `--limit` 个。

### 本地只读网页面板

```sh
issue-radar ui [--port 8789] [--host 127.0.0.1] [--repos FILE] [--label L1,L2] [--limit N]
```

默认在 `http://127.0.0.1:8789` 启动一个内嵌的单页面板（HTML/CSS/JS 全部 `go:embed`，支持浅色/深色主题、中英双语切换，无第三方依赖）：

| 参数 | 默认 | 说明 |
|------|------|------|
| `--port N` | `8789` | 监听端口 |
| `--host ADDR` | `127.0.0.1` | 监听地址（默认仅本机回环；无鉴权，不要暴露到不可信网络） |
| `--repos FILE` | `repos.txt` | 仓库清单文件 |
| `--label LIST` | 无 | 同 `scan --label` |
| `--limit N` | `30` | 同 `scan --limit` |

接口：

- `GET /api/report` — 返回与 `scan --json` 完全相同的 JSON（同一 `core.Report` 结构、复用现有 scan 逻辑与 gh runner）。首次请求触发扫描，之后返回缓存结果。
- `GET`/`POST /api/refresh` — 强制重扫并返回新报告。

页面展示候选 issue（排名、仓库、issue 链接、标题、标签、认领与联动 PR 状态、评论数、`merged30`、排序原因）、被跳过的 issue、unverified issue，以及仓库级错误；支持按仓库/状态筛选和全文搜索。仓库级错误原样展示，不影响页面其它内容。

面板支持中英双语：右上角的「中文 / EN」开关会即时切换所有标题、表头、按钮、提示、tooltip、空状态与错误文案，选择记在 `localStorage`（`issue-radar-lang`），首次访问按浏览器语言自动选择（中文 → 中文，其它 → 英文），并同步更新 `<html lang>`。报告数据本身——issue 标题、标签、排序原因、仓库错误——按扫描结果原样展示。

## 判定规则（不是黑箱）

每个仓库拉三样东西：

1. **维护者活跃度 `merged30`**（近 30 天已合并 PR 数）：
   `gh api -X GET search/issues -f q='repo:<r> is:pr is:merged merged:>=<30天前的 UTC 日期>' -f per_page=1` 的 `total_count`。
2. **开放 issue**：
   `gh issue list --repo <r> --state open --limit N --search sort:updated-desc --json number,title,url,labels,createdAt,updatedAt,assignees,comments`
   （`sort:updated-desc` 让 `--limit` 表示「最近更新的 N 个」）。
3. **每个 issue 的 timeline**：
   `gh api repos/<r>/issues/<n>/timeline?per_page=100`（每个 issue 一次请求）。

### 硬过滤（命中即进 `skipped`，并写明原因）

- **已认领 `claimed`**：assignee 非空，**或**评论里出现 `/claim`。
  - `/claim` 匹配：大小写不敏感的 `/claim` 词元，前后不能紧邻英文字母/数字/下划线。`/claim`、`` `/claim` ``、`/Claim please` 算；`/claimed`、`/claiming`、`example.com/claim` 不算。
  - 评论来源是 `gh issue list --json comments` 内嵌的评论**首页**（最多 100 条，GitHub 默认时间升序）。第 100 条之后的 `/claim` 看不到。
  - 任意评论者写的都算（包括 bot、引用、代码片段）；不解析某个认领机器人的专用协议。assignee 和 `/claim` 同时存在时 `claim_source` 记为 `assignee`。
- **有联动 PR `has_linked_pr`**：timeline 中 `event == "cross-referenced"` 且 `source.issue.pull_request` 非空的事件（`PR 引用 issue`；普通 issue 之间的互相引用不算）。open / closed / merged 都算，跨仓库的引用也算。只取 timeline 第一页（100 条事件）。

硬过滤之外，如果某个 issue 的 timeline 请求失败，该 issue 标 `status: "unverified"` + `error`，放进 `skipped`（不推荐、也不丢错误）。已认领的 issue 如果 timeline 失败，仍按 claimed 跳过（linked PR 视为未知）。

### 排序与打分

进入 `issues` 的可做 issue 按以下顺序排：

1. `score = merged30`（近 30 天已合并 PR 数）降序；
2. `updated_at` 降序（越新越前）；
3. repo 升序、issue 号升序（保证每次输出稳定）。

`rank` 从 1 开始编号。每条都带 `reason`（人读字符串）和 `reasons`（拆分后的数组），例如：

```
unclaimed; no linked PR; 70 merged PRs in 30d; updated 2h ago
```

跳过原因示例：`claimed: assigned to @alice`、`claimed: /claim by @bob`、`has linked PR: cli/cli#15000`（超过 3 个联动 PR 时 reason 显示前 3 个 + `(+N more)`，完整列表在 JSON 的 `linked_prs`）。

## 输出

### 默认表格

| 列 | 含义 |
|----|------|
| `REPO#NUM` | `owner/name#number` |
| `AGE` | issue 创建至今：`now` / `7m` / `3h` / `5d` |
| `COMMENTS` | 评论数；到达 100 时显示 `100+`（见限制） |
| `MERGED30` | 近 30 天已合并 PR 数；超过 search 1000 窗口显示 `1000+` |
| `LABELS` | 标签逗号连接，过宽截断成 `…` |
| `TITLE` | 标题，过宽截断成 `…`（宽度按终端列，CJK 算 2 列） |
| `REASON` | 推荐或跳过原因；失败行显示 `unverified: <错误文本>` |

表格先列可做 issue（按排名），再列 unverified 的 issue，再列 unverified 的仓库；底部一行汇总：actionable / skipped / unverified issue / unverified repo / 扫描仓库数 / labels；没有可做 issue 时输出 `No actionable issues found.`，仍打印汇总。

颜色仅在 stdout 是终端时开启（`--no-color` / `NO_COLOR` 关闭）：`MERGED30` 有合并数绿色、0 黄色，未验证原因红色，标签灰色。

仓库失败不影响其它仓库，例如仓库不存在时（退出码仍为 0，错误文本有省略）：

```
REPO#NUM                                AGE  COMMENTS  MERGED30  LABELS  TITLE  REASON
haveqqq/definitely-not-a-real-repo-xyz  -    -         -         -       -      unverified: gh api -X GET search/issues ...: gh: Validation Failed (HTTP 422)
```

### `--json`

字段稳定，供 bot / 后续 UI 使用。所有数组在 JSON 里都是 `[]`，不会是 `null`。真实输出节选（2026-12-16，`cli/cli --limit 8`，只保留 1 条 issue 和 1 条 skipped）：

```json
{
  "generated_at": "2026-12-16T05:08:01Z",
  "options": {
    "labels": [],
    "limit": 8,
    "window_days": 30
  },
  "repos": [
    {
      "repo": "cli/cli",
      "status": "ok",
      "merged30": 70,
      "merged30_capped": false,
      "issues_scanned": 8,
      "actionable": 5,
      "skipped": 3,
      "unverified_issues": 0
    }
  ],
  "issues": [
    {
      "rank": 1,
      "repo": "cli/cli",
      "number": 14949,
      "title": "extension install: ad-hoc re-signing of darwin-arm64 binaries breaks Developer ID signed extensions",
      "url": "https://github.com/cli/cli/issues/14949",
      "status": "ok",
      "created_at": "2026-11-05T15:41:39Z",
      "updated_at": "2026-12-16T03:06:33Z",
      "comments": 1,
      "comments_truncated": false,
      "labels": ["bug", "priority-3", "gh-extension", "stale"],
      "assignees": [],
      "claimed": false,
      "has_linked_pr": false,
      "linked_prs": [],
      "merged30": 70,
      "score": 70,
      "reason": "unclaimed; no linked PR; 70 merged PRs in 30d; updated 2h ago",
      "reasons": ["unclaimed", "no linked PR", "70 merged PRs in 30d", "updated 2h ago"]
    }
  ],
  "skipped": [
    {
      "repo": "cli/cli",
      "number": 14948,
      "title": "gh run watch fails intermittently when called immediately after gh workflow run",
      "url": "https://github.com/cli/cli/issues/14948",
      "status": "ok",
      "created_at": "2026-11-05T13:24:34Z",
      "updated_at": "2026-12-16T03:06:34Z",
      "comments": 1,
      "comments_truncated": false,
      "labels": ["bug", "priority-3", "gh-run", "stale"],
      "assignees": [],
      "claimed": false,
      "has_linked_pr": true,
      "linked_prs": [
        {
          "repo": "cli/cli",
          "number": 15000,
          "title": "Provide verified build versions to triage",
          "url": "https://github.com/cli/cli/pull/15000",
          "state": "closed",
          "merged": true
        }
      ],
      "merged30": 70,
      "score": 70,
      "reason": "has linked PR: cli/cli#15000",
      "reasons": ["has linked PR: cli/cli#15000"]
    }
  ],
  "errors": []
}
```

字段说明：

- 顶层：`generated_at`、`options`（`labels` / `limit` / `window_days`）、`repos`（按输入顺序的每仓库摘要）、`issues`（可做 issue，已排序并带 `rank`）、`skipped`（被过滤的 + unverified 的 issue，按 repo/号排序）、`errors`（仓库级失败，`{repo, error}`）。
- `repos[]`：`repo`、`status`（`ok` | `unverified`）、`merged30`、`merged30_capped`、`issues_scanned`、`actionable`、`skipped`、`unverified_issues`，失败时多一个 `error`。
- 可做 issue（`issues[]`）的字段就是上例 `issues[0]` 的全部键；`skipped[]` 在可做字段基础上可能多出 `claim_source`（`assignee` | `/claim`）、`claimed_by`（assignee 列表或写 `/claim` 的用户 login）、`error`（仅 `status: "unverified"`）。`skipped[]` 没有 `rank`。`issues[]` 里不会出现 `claim_source` / `claimed_by` / `error`。
- `linked_prs[]`：`repo`、`number`、`title`、`url`、`state`（`open` | `closed`）、`merged`（是否已合并）。

## 退出码

| 码 | 含义 |
|----|------|
| `0` | 成功（即使有仓库 `unverified` 也返回 0） |
| `1` | 失败：读不到 / 解析不了仓库清单（含非法行），或输出 JSON 失败 |
| `2` | 用法错误：未知命令、未知参数、多余位置参数、`--limit < 1` |

## 已知限制

- **search 的 1000 上限**：GitHub Search API 只保证前 1000 条结果可检索。`merged30` 只读响应的 `total_count`；当 `total_count > 1000` 时标 `merged30_capped: true`，表格/原因显示 `1000+`（把 1000 以上当作不可验证），排序仍用 API 返回的 `total_count`。另外 search 接口有独立限流（已认证约 30 次/分钟），本工具每个仓库发 1 次 search。
- **评论只取首页**：`gh issue list --json comments` 只内嵌前 100 条评论，所以评论数最多计到 100（`comments_truncated: true`，表格显示 `100+`），第 100 条之后的 `/claim` 检测不到。不做额外翻页请求。
- **timeline 只取首页**：每个 issue 发一次 `timeline?per_page=100`，不翻页；超过 100 条事件之后的 cross-reference 可能漏掉。
- **`/claim` 是文本近似**：任何含该词元的评论都算——包括 bot、引用回复、代码片段；不识别 `/assign`、`take` 等其它认领约定；不校验认领者是否就是自己，也不判断仓库是否有正式的认领流程。
- **联动 PR 口径较宽**：任何 cross-referenced PR（含已关闭但未合并的、来自其它仓库的 PR）都会把 issue 过滤掉；一个 issue 被无关仓库的 PR 引用也会被隐藏。只取第一页 timeline。
- **不判断贡献政策**：不检查 CLA、贡献指南、PR 模板、issue 规范等——那是 pr-preflight 的事。本工具只回答「这个 issue 现在看起来值不值得接」。
- **不分析具体维护者**：`merged30` 是仓库级指标，不区分是谁合并/评审的。
- **请求数与限流**：每个 issue 1 次 timeline 请求（加每仓库 1 次 search + 1 次/标签 issue list）；默认并发 4（仓库级与 issue 级各自 4）。实测 `cli/cli --limit 8` 约 5 秒。受 GitHub core API 5000 次/小时限流；没有重试，失败直接标 unverified。
- **`gh api` 的 POST 坑**：`gh api search/issues -f q=...` 因为带 `-f` 会默认 POST 导致 404；所以命令里显式带 `-X GET`。
- **只看开放 issue**，且 `--limit` 检查的是「最近更新」的 N 个；长期没动静的老 issue 不会被看到。
- **权限前提**：本机 `gh` 已登录并有目标仓库读权限（公开仓库一般没问题；私有仓库 / SSO 需要对应授权）。
- **不做仓库去重外的输入修正**：仓库清单里写错的 `owner/name` 会导致该仓库一行 `unverified`（退出码仍 0）；格式非法的行则直接退出 1。

## 测试

```sh
go test ./...
go vet ./...
gofmt -l .
go build -o dist/issue-radar.exe ./cmd/issue-radar
```

核心逻辑通过可注入的 `core.Runner`（`gh` 子进程抽象）配 fake 输出做单测（`internal/core/radar_test.go`、`internal/core/repos_test.go`、`cmd/issue-radar/main_test.go`），覆盖：

- `/claim` 识别（词元边界、大小写、URL/`/claimed` 反例）与 assignee 认领；
- linked PR 识别（多个 cross-ref、merged 标记、忽略普通 issue 互相引用、跨仓库 PR）；
- 硬过滤与排序（merged30 降序 → updated 降序 → 稳定 tie-break）、`rank`/`score`/`reason`；
- `--label` 多标签 OR 查询合并、按 issue 去重、截断到 `--limit`；
- 1000 上限标记；
- 表格与 JSON 渲染（列名、ANSI 只在着色模式出现、JSON 字段集合稳定）；
- 网页面板文案表（中英 key 一致、占位符对应、每条文案都被 `ui.html` 使用）与「中文 / EN」切换入口；
- 仓库级错误隔离（某仓库失败只标 unverified，其它仓库正常）、issue 级 timeline 失败标 unverified、退出码。

## 目录结构

```
cmd/issue-radar/main.go         CLI、参数、表格渲染、JSON 输出
cmd/issue-radar/main_test.go    CLI 与渲染测试
cmd/issue-radar/ui.go           ui 子命令：本地 HTTP 服务、/api/report、/api/refresh
cmd/issue-radar/ui.html         内嵌单页面板（原生 HTML/CSS/JS，中英双语）
cmd/issue-radar/i18n.go         网页面板文案表（中英两份），启动时注入 ui.html
cmd/issue-radar/ui_test.go      面板的 httptest + fake gh 测试
internal/core/runner.go         Runner 接口 + gh 子进程实现
internal/core/repos.go          repos.txt 解析与校验
internal/core/radar.go          采集、判定、打分排序、JSON 结构
internal/core/*_test.go         fake gh 单测
repos.txt.example               仓库清单示例
```
