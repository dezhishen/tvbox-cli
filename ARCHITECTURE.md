# TVBox 远程控制 SDK — 架构设计

目标：让外部程序（CLI / MCP / 脚本 / 别的 AI 生成的代码）控制电视上 FongMi TVBox 的播放，
**只使用 TVBox 自身 HTTP 服务（9978 起）**，不依赖 adb、不依赖外部采集站。

---

## 1. 目标与非目标

### 目标
- 读播放状态（剧名、集名、进度、时长、真实播放地址、是否在播）
- 播放控制（play / pause / stop / prev / next / repeat / replay）
- 在电视端用电视自己的源搜索（跳结果页）
- ADB 可用时读取搜索结果，按关键字/序号选片并确认播放
- 用户报“第 x 行第 y 列”时，用 `play-result` 模拟方向键并点 OK
- 刷新电视端数据（首页/详情/播放页/直播/分类/弹幕/字幕）
- 发弹幕
- 跨语言可移植：契约清晰到另一份实现能只读本文档就写出来

### 非目标
- 不推送内容到电视（`do=push` 不封装；需求方明确不要外部资源注入）
- 不做投屏/多设备同步（`do=cast`/`do=sync` 仅记录在文档里，不实现）
- 不做触摸/坐标点击（没有对应 HTTP 接口）；ADB 也只用于读取 UI 层级和
  发送方向键/点击可点击元素，不做屏幕坐标猜测
- 不解析电视画面（播放器是硬件叠加层，截图全黑）

## 2. 系统边界

```
┌────────────────┐    HTTP :9978    ┌──────────────────────┐
│  SDK / MCP     │ ───────────────► │ TVBox App (Android)  │
│  (本机/容器)    │ ◄─────────────── │  NanoHTTPD 服务       │
└────────────────┘   JSON / "OK"    │   ├ /media  播放快照   │
        │                          │   ├ /action 控制面     │
        │                          │   └ /remote/key 按键   │
        │                          │  PlaybackService      │
        ├──── adb shell ─────────► │  ExoPlayer(media3)    │
        │      uiautomator dump     └──────────────────────┘
        ▼      input tap/keyevent
   调用方（AI/脚本）
```

- SDK 与电视同一局域网；无鉴权、无 TLS。
- ADB 是可选的旁路：用于读取 UI 层级和点击/按键；不配置时只用 HTTP。
- SDK 不感知源、不解析视频地址语义，只透传电视给的状态。
- 电视端服务无保活，SDK 必须能处理「端口不在」这一等公民。

## 3. 分层

```
transport    HTTP 客户端（超时、重试、form 编码）
protocol     端点 + 参数映射，返回原文 / JSON
domain       PlaybackSession、ControlAction、RefreshTarget 等值对象与校验
application  TVBoxClient 门面：discover / status / controlAndVerify / search ...
adapters     CLI、MCP server、HTTP 网关（可选）
```

分层的唯一硬约束：**transport 之上不允许出现 adb / shell / 截图逻辑**。

## 4. 值对象

```ts
type PlaybackState = "idle" | "buffering" | "paused" | "playing" | "ended" | "error";

interface PlaybackSession {
  state: PlaybackState;
  stateCode: number;      // 0..5，保留原始值
  playing: boolean;       // stateCode === 3
  positionMs: number;
  durationMs: number;
  progress: number;       // 0..1，duration=0 时 0
  speed: number;
  title: string;
  episode: string;        // 服务端字段名是 artist
  url: string;
  artwork: string;
}

type ControlAction = "play" | "pause" | "stop" | "prev" | "next" | "repeat" | "replay";
type RefreshTarget = "home" | "live" | "detail" | "player" | "category" | "danmaku" | "subtitle";

interface Device { host: string; port?: number; name?: string; }
```

`episode` 的来源是 `/media` 的 `artist` 字段（TVBox 把文件名塞在 artist 里，`title` 是剧名）。
保留两者，不要重命名底层字段，否则跨实现不一致。

## 5. 关键设计决策

| # | 决策 | 理由 |
|---|---|---|
| D1 | 端口动态发现（9978–9998 扫描），不硬编码 | 服务端启动时找第一个空闲端口 |
| D2 | 缓存端口，请求失败时重新扫描一次 | 覆盖端口漂移，避免每次请求都扫 21 个端口 |
| D3 | 所有控制动作「发完必校验」 | 服务端无会话/未知 type 也回 `OK`，不能看返回码 |
| D4 | 中文参数一律 percent-encode | NanoHTTPD 按 ISO-8859-1 解码，否则乱码 |
| D5 | 不封装 `do=push` | 需求方只要「控制电视」，不要外部推送 |
| D6 | 端口不可达不重试拉起 App | HTTP 层无能力拉起；交给调用方提示「电视端把 App 调到前台」 |
| D7 | 提供离线 mock server | 无电视时也能开发/跑测试 |
| D8 | 搜索只当「切界面」动作，不返回结果 | 结果是电视端渲染的列表，没有数据接口 |

## 6. 错误模型

```ts
enum Code {
  PORT_NOT_FOUND   = "port_not_found",    // 9978-9998 全部不可达
  REQUEST_TIMEOUT  = "request_timeout",
  SERVER_ERROR     = "server_error",      // 非 2xx / 连接被重置
  NO_SESSION       = "no_session",        // /media 返回 {}
  INVALID_ARGUMENT = "invalid_argument",
  VERIFY_FAILED    = "verify_failed",     // 控制动作发了但状态没变
}
```

规则：
- `status()` 在 `{}` 时**不报错**，返回 `null`/`None`（「没有会话」是正常态）。
- `pause()` 之类的动作若 `NO_SESSION`，直接抛错，不发请求。
- `controlAndVerify()` 在 1.5s 内轮询 `/media`，状态未变则 `VERIFY_FAILED`（附前后快照）。

## 7. 动作语义：fire-and-forget + verify

服务端 `onControl` 是 `App.post(...)` 异步投递，HTTP 返回先于播放器状态变化。
标准流程：

```
POST /action do=control&type=pause   → "OK"
GET  /media                          → state 3
sleep 300ms
GET  /media                          → state 2  ✓
```

建议实现：最多轮询 5 次、每次 300ms，任一次满足期望即成功；
失败返回 `VERIFY_FAILED` 并带上 `before/after` 快照，便于调用方判断。

期望映射：

| 动作 | 期望 state | 附加判据 |
|---|---|---|
| play | 3 | position 递增 |
| pause | 2 | position 不变（两次采样差 < 500ms） |
| stop | 无会话（`{}`）或 0 | — |
| next/prev/replay/repeat | 任意 | 只校验 url/episode 变化 |

## 8. 端口与健康检查

```
discover(): for p in 9978..9998: GET / (timeout 1.5s) → 200 即采用
ensure():   port 已缓存 → 直接请求；失败 → discover() 一次；仍失败 → PORT_NOT_FOUND
```

- 扫描全程上限 ~3s（21 端口 × 150ms 并发亦可）。
- 不要用 ping/TCP 探测代替 HTTP：NanoHTTPD 只在应用层响应，`/` 是稳定探针。
- 返回 200 的可能是同一端口的旧实例，`/media` 内容可作二次确认（可选）。

## 9. 设备模型

```ts
interface ClientOptions {
  host: string;
  port?: number;
  timeoutMs?: number;       // 默认 5000
  verifyAttempts?: number;  // 默认 5
  verifyIntervalMs?: number;// 默认 300
}
```

多台电视：`Map<name, TVBoxClient>`。设备发现不做（无 mDNS 能力），由配置给定 host。

## 10. MCP 工具映射（若要做成 MCP）

| 工具 | 入参 | 出参 |
|---|---|---|
| `tv_status` | — | `PlaybackSession \| null` |
| `tv_control` | `action: ControlAction`, `verify?: boolean` | `{ok, before, after}` |
| `tv_search` | `word: string` | `{sent: true, mode, results?}`；ADB 可用时返回可播放列表 |
| `tv_play_result` | `row/col` 或 `keyword` 或 `index` | `{keys?, selected?, verified, needsChoice?}` |
| `tv_refresh` | `target: RefreshTarget`, `path?`, `siteKey?` | `{ok}` |
| `tv_danmaku` | `text: string` | `{ok}` |

工具描述里必须写清：
1. `tv_control` 的 `ok` 以状态校验为准，不是 HTTP 200；
2. `tv_search` 在没有 ADB 时只改变电视界面，不返回结果列表；
3. `tv_play_result` 依赖 ADB 读取 UI，或多个匹配时需要用户确认；
4. 焦点移动依赖电视端 UI 布局，不是像素坐标点击。

## 11. 目录结构

```
tvbox-cli/
├── main.go                 # 唯一的根目录 Go 文件：tvctl 入口
├── SPEC.md                 # 接口契约（唯一事实源）
├── ARCHITECTURE.md         # 本文
├── LICENSE
├── tvbox/                  # SDK 核心：Client / Registry / Transport / 标准数据
│   ├── client.go
│   ├── registry.go
│   ├── transport.go
│   ├── types.go
│   ├── errors.go
│   ├── version.go
│   ├── options.go
│   ├── capability.go
│   └── sdk_test.go
├── adapters/v5x/           # 版本适配器 + 可复用能力实现
├── adb/                    # 可选：adb 执行、设备发现、uiautomator 解析、下载
├── cli/                    # CLI 核心、配置、稳定 JSON、update、adb 命令
├── cmd/tvbox-mock/         # 本地假电视入口
├── mock/
│   ├── mock.go             # go:embed 路由与状态机
│   ├── README.md           # 文件名即路径、扩展方式
│   └── data/
│       ├── root.json       # GET /
│       ├── version.json    # GET /version
│       ├── media/*.json    # /media 状态快照
│       └── action/**/*.json# do=control/search/refresh/... 变体
└── README.md
```

## 12. 测试策略

1. **契约测试（离线）**：`mock` 包使用 `go:embed` 加载 JSON，`httptest` 启动假电视，覆盖
   - `/media` 返回 `{}`、playing、paused 三种
   - `/action` 未知 do 静默回 `OK`
   - 中文参数解码正确性（mock 记录 `word` 原文）
   - 文件名路由：新增 `data/<path>.json` 即新增接口
2. **真机测试**：调用方播放中调用 `pause` → 断言 `state=2` 且 position 冻结 → `play` 恢复。
3. **端口漂移测试**：手动改端口，验证 `ensure()` 重新发现。
4. **端到端回归**：搜索后 5s 内 `GET /media` 仍可达、App 前台仍在 TVBox（用于发现异常退出）。
5. **ADB 契约测试**：用 fake runner 模拟 `adb version/devices`、`uiautomator dump`、
   `input tap`，覆盖 UI XML 解析、关键字筛选、多结果确认和 click 坐标；
   下载测试用本地 zip 验证 platform-tools 解压。

## 13. 已知限制

- 没有 ADB 时无法按像素坐标选片，`play-result` 只能通过 `/remote/key`
  模拟焦点移动，结果依赖电视端 UI 的焦点顺序，旧版本可能没有该接口。
- 有 ADB 时仍依赖 `uiautomator` 暴露的可点击节点；若电视端 UI 不暴露文本或
  焦点顺序异常，需要 `adb ui` 排查。
- 没有 ADB 时无法读取搜索结果文本（只有界面，没有数据接口）。
- 无法保证端口常开（App 无保活）。
- 播放器画面截图为黑屏（硬件叠加层），不能做图像识别。

## 14. 版本兼容

| App | /media | control | search |
|---|---|---|---|
| 5.6.3 | 恒 `{}` | 静默无效 | 可用 |
| 5.8.9 | 可用 | 可用 | 可用 |
| 5.9.0 | 可用 | 可用 | 可用 |

SDK 应在 `status()` 首次调用时记录 App 版本（若调用方能提供），以便排障时对照。

---

## 15. Go 落地：能力注册中心、版本适配与稳定 CLI 契约

实际实现位于根目录 `main.go`、`tvbox/`、`adapters/v5x`、`cli/`。本文前面的
值对象与错误模型保持不变，本节描述新增的解耦机制。

### 15.1 分层

```
main.go
  └─ cli（命令插件，只依赖 Client + 标准数据 + 固化 JSON DTO）
       └─ tvbox.Client（按能力路由）
            ├─ Registry（AdapterFactory / VersionProbe / Command）
            ├─ VersionInfo（运行时探测，或 -version 覆盖）
            └─ adapters/v5x（版本适配器，组合可复用能力实现）
                 └─ Transport（HTTP、端口发现、UTF-8 form 编码）
```

CLI 与协议层之间没有直接依赖。新增命令不需要改 CLI 核心；新增版本不需要改 Client。

### 15.2 版本适配

- `Client` 首次调用能力时读取版本，缓存 `Options.VersionTTL`。
- 版本来源：`Options.Version` > 响应头探测 > `GET /` HTML 探测 > `unknown`。
- `Registry.Resolve(version, capability)` 选择 `Priority()` 最高且声明该能力的工厂。
- 一个工厂可覆盖多个版本（`v5x-modern` 覆盖 >=5.8.0 与未知版本），
  只有真正变化的接口才需要新实现。
- 能力实现按接口拆开：`StatusCap`、`ControlCap`、`KeyCap`、`SearchCap`、`RefreshCap`、
  `DanmakuCap`。新版本适配器可以只替换其中一个，其余直接复用。

### 15.3 插件注入：`_` 引入 + `init()`

插件包在 `init()` 中向 `DefaultRegistry()` 注册；入口文件只做 blank import：

```go
import (
    tvbox "github.com/dezhishen/tvbox-cli/tvbox"
    _ "github.com/dezhishen/tvbox-cli/adapters/v5x"
)
```

```go
func init() {
    if err := tvbox.RegisterAdapter(myFactory{}); err != nil {
        panic(err)
    }
}
```

CLI 命令同样以插件方式注册；`cli` 包在 `init()` 中注册内置命令。
需要隔离测试时使用 `tvbox.NewRegistry()` 并显式调用 `Register`，不要写全局注册。

### 15.4 CLI 稳定 JSON

`cli/contract.go` 定义 `schema_version`、`cli_version` 和命令 DTO。
JSON 字段跟随 CLI 自身版本，适配器/插件的变化不会泄漏到外部契约：

```json
{
  "schema_version": "1.0",
  "cli_version": "0.0.2",
  "ok": true,
  "command": "status",
  "data": {"active": true, "session": {"state": "playing"}},
  "error": null
}
```

失败时 `ok=false`、`data=null`、`error={code,message}`。新增插件应把内部数据映射到
`cli` 包已有的 DTO，或为新命令定义新的稳定 DTO，不要直接序列化 SDK 内部类型。

### 15.5 配置文件

CLI 默认读取 `$HOME/tvbox-cli/config.yaml`，可用 `-c/--config` 覆盖。
支持 `host`、`port`、`version`、`timeout`、`json`、`update_channel`，以及可选的 `adb` 配置组：
`enabled`、`path`、`host`、`port`、`serial`、`timeout`、`wait`。
优先级：默认值 < 配置文件 < `TVBOX_HOST` / `TVCTL_UPDATE_CHANNEL` < 命令行参数。

### 15.6 ADB 选片层

`adb/` 是独立的可选层，不进入 `tvbox.Client` 的能力路由：

```
cli search / play-result
  ├─ tvbox.Client：触发 HTTP 搜索、/remote/key 回退、/media 确认
  └─ adb.Client：adb devices/connect、uiautomator dump、input tap/keyevent
```

- `adb.enabled=true` 且 `Ready()` 确认设备可用时才走 ADB；否则行列模式回退 HTTP。
- `search` 在 ADB 可用时把 UI 中可点击元素归一化为 `Result{index,text,bounds,x,y}`，
  并写入配置目录的 `last-search.json`；`play-result index N` 重新搜索后按序号点击。
- `play-result keyword` 匹配关键字；多个匹配时交互询问，非交互返回 `needs_choice`。
- 点击后先等 `/media` 会话，再尝试点击 UI 中“播放”按钮，最后发送 DPAD_CENTER。
- `adb setup` 可下载 Google platform-tools、连接设备并写回配置；
  `adb status/devices/ui` 用于排障。

---

## 16. 发布与自更新

- 仓库：`https://github.com/dezhishen/tvbox-cli`
- 安装只允许从 GitHub Releases 下载，不提供 `go install` 或包管理器安装。
- `.goreleaser.yml` 产出压缩包资产：
  `tvctl_<os>_<arch>.tar.gz`（Windows 为 `.zip`），包内含 `tvctl`、`SKILL.md`、`LICENSE`，
  不含 mock；同时生成 `checksums.txt`。
- `.github/workflows/release.yml` 在推送 `v*` tag 时运行测试并发布 Release。
- `.github/workflows/build.yml` 在 `main` 推送时交叉编译并打包同样结构的压缩包，
  通过 `actions/upload-artifact` 上传 Actions Artifacts（不含 mock）。
- `tvctl update [--check] [--force] [--channel stable|preview]` 是 `NoClient` 命令，
  不需要 `-host`，但会读取配置中的 `update_channel`：
  1. stable 请求 `.../releases/latest`；preview 请求 `.../releases?per_page=100`
     并选择语义化版本最高的非草稿发布
  2. 按 `runtime.GOOS/GOARCH` 选择 `.tar.gz` / `.zip` 资产
  3. 优先使用 GitHub asset `digest`，否则读取 `checksums.txt`，校验归档 SHA-256
  4. 只接受 `https://github.com/.../releases/download/...` 的下载地址
  5. 下载归档、解压出 `tvctl`，写入可执行文件同目录的临时文件后原子替换
     （Windows 写 `.new`，退出后替换）
- `Command.Local` 让 CLI 在本地命令场景跳过 `tvbox.New`/host 校验；
  `Command.NoClient` 仍读取配置但不创建 `tvbox.Client`（`update` 用它读取 `update_channel`）。
- 更新通道：`stable` 使用 `/releases/latest`；`preview` 读取发布列表，过滤草稿，
  按语义化版本选择最高发布（包含 `-preview/-rc/-beta`）。
