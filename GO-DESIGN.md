# Go 实现设计（tvbox 包）

> 本文是给 Go 开发者的落地方案。接口契约以 `SPEC.md` 为准，分层与错误模型见 `ARCHITECTURE.md`。
>
> **状态：已落地并编译测试。** 根目录只保留 `main.go`；SDK 位于 `tvbox/` 包，
> 版本适配在 `adapters/v5x`，CLI 在 `cli/`。本文保留为设计说明。插件约定为
> blank import + `init()`，CLI 的稳定 JSON 契约见 `cli/contract.go` 与
> `skills/tvbox-cli/SKILL.md`。

## 1. 包结构

```
tvbox-cli/
├── go.mod
├── main.go                 tvctl 入口
├── tvbox/
│   ├── client.go           Client、Options、端口发现、HTTP 传输
│   ├── registry.go         AdapterFactory / VersionProbe / Command
│   ├── capability.go       能力接口与 CapSet
│   ├── version.go          运行时版本探测
│   ├── types.go            Session / ControlAction / RefreshTarget
│   ├── errors.go           错误类型与错误码
│   └── sdk_test.go         契约测试
├── adapters/v5x/           版本适配器
├── cli/                    CLI 命令、配置、稳定 JSON、update
└── cmd/tvbox-mock/         本地假电视
```

依赖只用标准库：`net/http`、`net/url`、`encoding/json`、`time`、`context`。不要引第三方 HTTP 库，接口很简单。

## 2. 类型定义

```go
package tvbox

import "time"

// Options 客户端配置。Host 必填，其余有默认值。
type Options struct {
	Host             string        // 电视 IP，例如 "192.168.6.145"
	Port             int           // 0 = 自动发现（9978-9998）
	Timeout          time.Duration // 默认 5s
	VerifyAttempts   int           // 默认 5
	VerifyInterval   time.Duration // 默认 300ms
	AutoRediscover   bool          // 请求失败时重新扫描端口，默认 true
}

type Client struct {
	opts Options
	http *http.Client
	port int
	mu   sync.RWMutex
}

// StateCode 对应 ExoPlayer 的 PlaybackState。
type StateCode int

const (
	StateIdle      StateCode = 0
	StateBuffering StateCode = 1
	StatePaused    StateCode = 2
	StatePlaying   StateCode = 3
	StateEnded     StateCode = 4
	StateError     StateCode = 5
)

// Session 是 /media 的归一化结果。没有播放会话时返回 nil。
type Session struct {
	StateCode StateCode
	State     string // idle/buffering/paused/playing/ended/error
	Playing   bool
	Position  time.Duration
	Duration  time.Duration
	Progress  float64 // 0..1
	Speed     float64
	Title     string
	Episode   string // 服务端字段 artist
	URL       string
	Artwork   string
}

// rawMedia 严格对应服务端 JSON。
type rawMedia struct {
	State    int     `json:"state"`
	Speed    float64 `json:"speed"`
	Duration int64   `json:"duration"`
	Position int64   `json:"position"`
	URL      string  `json:"url"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Artwork  string  `json:"artwork"`
}
```

## 3. 客户端与端口发现

```go
func New(opts Options) (*Client, error) // 校验 Host、填默认值，不发起网络请求

// Discover 扫描 9978-9998，GET / 返回 200 即采用。并发扫描更快。
func (c *Client) Discover(ctx context.Context) (int, error)

// ensurePort 使用缓存端口；失败且 AutoRediscover 时重新发现一次。
func (c *Client) ensurePort(ctx context.Context) error

func (c *Client) do(ctx context.Context, method, path string, form url.Values) ([]byte, error)
func (c *Client) action(ctx context.Context, form url.Values) (string, error) // POST /action
```

实现要点：

- 扫描用 `errgroup` 式的信号量并发，或 21 个 goroutine + `context.WithTimeout(3s)`；串行也行（每端口 150ms）。
- `ensurePort` 先试缓存端口，`net.OpError`/超时则 `Discover` 一次，仍失败返回 `ErrPortNotFound`。
- 请求体：`url.Values.Encode()` 已经做 UTF-8 percent-encode，**不要手拼 query**。
- `Content-Type: application/x-www-form-urlencoded`。
- 读响应上限 64KB，`/media` 正常 < 2KB。

## 4. 媒体状态

```go
// Status 读取 /media。无会话返回 (nil, nil)——这是正常状态，不是错误。
func (c *Client) Status(ctx context.Context) (*Session, error)

// WaitSession 轮询直到出现播放会话，用于"刚点了播放"的场景。
func (c *Client) WaitSession(ctx context.Context, timeout time.Duration) (*Session, error)
```

归一化规则：

- 响应是 `{}` 或空 → `nil, nil`
- `Progress = float64(Position)/float64(Duration)`，`Duration == 0` 时置 0（别除零）
- `Playing = State == 3`
- `Episode` 取 `artist`

## 5. 控制与校验

```go
type Action string

const (
	ActionPlay   Action = "play"
	ActionPause  Action = "pause"
	ActionStop   Action = "stop"
	ActionPrev   Action = "prev"
	ActionNext   Action = "next"
	ActionRepeat Action = "repeat"
	ActionReplay Action = "replay"
)

func (c *Client) Control(ctx context.Context, a Action) error

// ControlAndVerify 是推荐入口：发动作 + 轮询校验。返回前后快照。
func (c *Client) ControlAndVerify(ctx context.Context, a Action) (before, after *Session, err error)
```

`Control` 的语义：只代表请求送达，**返回 nil 不代表生效**。校验逻辑：

```go
func wants(a Action, s *Session) bool {
	switch a {
	case ActionPlay:
		return s != nil && s.StateCode == StatePlaying
	case ActionPause:
		return s != nil && s.StateCode == StatePaused
	case ActionStop:
		return s == nil || s.StateCode == StateIdle
	default: // next/prev/repeat/replay：无法从快照判断内容变化
		return true
	}
}
```

`ActionPlay/Pause` 建议再加位置判据：暂停后两次采样 `position` 差 < 500ms。

## 6. 搜索 / 刷新 / 弹幕

```go
func (c *Client) Search(ctx context.Context, word string) error   // 空词返回 ErrInvalidArgument
func (c *Client) Refresh(ctx context.Context, target string, opts ...RefreshOption) (string, error)
func (c *Client) Danmaku(ctx context.Context, text string) error
func (c *Client) SendKey(ctx context.Context, key RemoteKey, action KeyAction, id string) (*KeyResult, error)
```

- `Search` 只把电视界面切到结果页，**SDK 本身拿不到结果列表**；
  CLI 在 ADB 可用时额外用 `uiautomator` 读取并返回列表。
- `Refresh` 的 target 白名单：`home live detail player category danmaku subtitle`；`home` 返回 `"home"`，其余 `"OK"`。
- `SendKey` 走 `/remote/key`，只能模拟 `up/down/left/right/ok/back/menu/0-9`；不提供触摸坐标。
  `id` 只在 `down/repeat/up/cancel` 动作时需要。CLI 的 `play-result row <r> <c>`
  用方向键 + `ok` 实现按焦点顺序选片。
- 三个控制方法都应在文档注释里写明「无播放会话时静默无效」。

### 6.1 可选 ADB 层（`adb/`）

ADB 不进入 `tvbox.Client` 的能力路由，而是独立的本地执行层：

```go
type Config struct { Enabled bool; Path, Host, Serial string; Port int; Timeout, Wait time.Duration }
type Client struct{ /* ... */ }
func (c *Client) Ready(ctx) (Status, error)
func (c *Client) DumpUI(ctx) (*UI, error)
func (c *Client) Tap(ctx, bounds Bounds) error
func (c *Client) KeyEvent(ctx, keycode int) error
func (c *Client) Devices(ctx) ([]Device, error)
```

- `uiautomator dump` 的 XML 解析为可点击元素，作为搜索结果/详情页按钮的来源。
- `play-result keyword <text>` 搜索后按关键字筛选；多个结果时交互询问，
  非交互返回 `needs_choice`，可改用 `--choice N`。
- `play-result index <n>` 读取上次 `search` 写入的 `last-search.json`，
  重新搜索后按序号点击。
- 点击后先轮询 `/media`，再尝试点击“播放”按钮，最后发 DPAD_CENTER 作为兜底。
- `adb setup/download` 支持从 Google platform-tools 下载 adb。
- 无 ADB 时行列模式回退 `/remote/key`；关键字/序号模式直接报 ADB 不可用。

## 7. 错误

```go
var (
	ErrPortNotFound   = errors.New("tvbox: no server in 9978-9998")
	ErrNoSession      = errors.New("tvbox: no playback session")
	ErrVerifyFailed   = errors.New("tvbox: action sent but state unchanged")
	ErrInvalidArg     = errors.New("tvbox: invalid argument")
	ErrServerResponse = errors.New("tvbox: unexpected response")
)

type VerifyError struct {
	Action Action
	Before *Session
	After  *Session
}
func (e *VerifyError) Error() string
func (e *VerifyError) Unwrap() error { return ErrVerifyFailed }
```

调用方用 `errors.Is` 判断，`errors.As` 拿前后快照。`Status` 遇到 `{}` 返回 `nil, nil`，不返 `ErrNoSession`。

## 8. CLI

```
tvctl -host 192.168.6.145 status
tvctl -host 192.168.6.145 pause
tvctl -host 192.168.6.145 play
tvctl adb setup --host 192.168.6.145
tvctl -host 192.168.6.145 search 犬夜叉
tvctl -host 192.168.6.145 play-result index 1
tvctl -host 192.168.6.145 play-result keyword 犬夜叉
tvctl -host 192.168.6.145 play-result row 2 3
tvctl -host 192.168.6.145 refresh player
```

输出建议：`status` 打一行人类可读（`playing 29:02/1:05:05 Doctor X：白色黑手党时代 S01E09.mp4`），加 `-json` 输出原始结构给脚本用。完整退出码见 `skills/tvbox-cli/SKILL.md`（ADB 失败为 8）。

自更新通道：`update --channel stable|preview`；预览通道读取 `/releases?per_page=100`，
按语义化版本选择最高的非草稿发布，稳定通道仍使用 `/releases/latest`。

## 9. 测试（无需真机）

用 `httptest.NewServer` 伪造 TVBox：

```go
func newFakeTVBox(t *testing.T) (*httptest.Server, *atomic.Int32) // 记录最后一次 state
```

必须覆盖的用例：

1. `/media` 返回 `{}` → `Status` 返回 `nil, nil`
2. `playing` → `paused` → `playing` 状态机（`ControlAndVerify` 成功）
3. 服务端回 `OK` 但状态不变 → `ErrVerifyFailed`（这是最关键的一条，真机行为就是这样）
4. 中文 `word` 被正确编码：mock 里断言 `r.FormValue("word") == "犬夜叉"`
5. 端口不可达 → `ErrPortNotFound`
6. 端口漂移：先监听 A，关闭后监听 B，第二次调用能重新发现

真机冒烟（手动）：播放中 `pause` → 断言 `StatePaused` 且两次 `Position` 不变 → `play` 恢复。

## 10. 可选：MCP 包装

工具层薄封装即可，不要重写逻辑：

| 工具 | 实现 |
|---|---|
| `tv_status` | `Status` |
| `tv_control` | `ControlAndVerify`，返回 `{ok, before, after}` |
| `tv_search` | `Search`；ADB 可用时附 UI 可点击结果 |
| `tv_play_result` | ADB keyword/index 点击，或 `SendKey` 方向键 + `ok` |
| `tv_refresh` | `Refresh` |
| `tv_danmaku` | `Danmaku` |

工具描述必须写：`ok` 以状态校验为准；无 ADB 时搜索结果在电视屏幕上、接口读不到；
有 ADB 时选片依赖 UI 可点击节点与焦点顺序，多个匹配需要用户确认。

## 11. 坑位清单（照抄别踩）

1. 中文参数不编码 → 电视端收到乱码搜索词。
2. 用 `OK` 判断控制成功 → 假成功，实际没动。
3. 硬编码 9978 → 换台设备/重启后就失效。
4. 把 `/media` 的 `{}` 当错误 → 首页时疯狂报错。
5. 用 `ping` 或 TCP 探测代替 HTTP → NanoHTTPD 只在应用层响应。
6. 在 SDK 里塞 adb/截图逻辑 → 越界，且截图对播放器全黑。
7. `duration` 为 0 时算进度 → 除零。
8. 期望 `stop` 后 `state=4` → 实际是会话消失（`{}`）或 `0`。

## 12. 版本事实

| App | /media | control | /remote/key | search |
|---|---|---|---|---|
| 5.6.3 | 恒 `{}` | 静默无效 | 未适配 | 可用 |
| 5.8.9 | 可用 | 可用 | 可用 | 可用 |
| 5.9.0 | 可用 | 可用 | 可用 | 可用 |

如果 `Status` 长期恒 `nil` 而电视确实在播，先怀疑 App 版本过低（5.6.3 现象）。
