---
name: tvbox-cli
description: 使用 tvctl 远程控制电视上的 TVBox（FongMi）：查看播放状态、播放/暂停/切集、搜索、通过 ADB 读取搜索结果、按关键字/序号选片、按行列模拟遥控、刷新、弹幕。包含仅 GitHub Release 安装、adb 配置组与下载、稳定 JSON 契约、自更新、退出码与排障。
---

# tvbox-cli 使用指南

`tvctl` 通过 TVBox App 自带的 HTTP 服务（9978–9998）控制电视播放。
可选配置 ADB：开启后能读取电视 UI，把搜索结果变成可播放列表，并按关键字或序号选片。
不配置 ADB 时仍可用 `/remote/key` 模拟方向键。

## 何时使用

- 查看电视当前播放的剧名、集名、进度、时长
- 播放 / 暂停 / 停止 / 上一集 / 下一集 / 重播
- 让电视端用当前源搜索、刷新页面、发送弹幕
- 配置 ADB 后读取搜索结果，用户按序号或关键字选片
- 用户告诉你“第 x 行第 y 列”时，用 `play-result` 模拟方向键并点 OK
- 在脚本里消费稳定的 JSON 输出
- 排查端口、版本兼容或“返回 OK 但没生效”的问题

不适用：触摸/像素坐标点击、投屏。
没有 ADB 时无法读取搜索结果，结果只在电视屏幕上；
`play-result` 只能按 UI 焦点顺序移动，不是按屏幕坐标点击。

## 安装（仅 GitHub Release）

只从 GitHub Releases 下载：

https://github.com/dezhishen/tvbox-cli/releases

不提供 `go install` 或包管理器安装。制品是压缩包：
`tvctl_<os>_<arch>.tar.gz`（Windows 为 `.zip`），包含 `tvctl`、`SKILL.md`、`LICENSE`，
并附带 `checksums.txt`。不包含 mock 相关文件。

Linux amd64：

```bash
curl -fL -O \
  https://github.com/dezhishen/tvbox-cli/releases/latest/download/tvctl_linux_amd64.tar.gz
curl -fL -O \
  https://github.com/dezhishen/tvbox-cli/releases/latest/download/checksums.txt
sha256sum -c checksums.txt --ignore-missing
tar -xzf tvctl_linux_amd64.tar.gz
sudo install -m 0755 tvctl /usr/local/bin/tvctl
```

macOS arm64：

```bash
curl -fL -O \
  https://github.com/dezhishen/tvbox-cli/releases/latest/download/tvctl_darwin_arm64.tar.gz
curl -fL -O \
  https://github.com/dezhishen/tvbox-cli/releases/latest/download/checksums.txt
shasum -a 256 -c checksums.txt --ignore-missing
tar -xzf tvctl_darwin_arm64.tar.gz
chmod +x tvctl
```

Windows：从 Releases 下载 `tvctl_windows_amd64.zip`，解压得到
`tvctl.exe`、`SKILL.md`、`LICENSE`。

升级：

```bash
tvctl update --check                         # 稳定通道，只检查
tvctl update                                 # 稳定通道，安装
tvctl update --check --channel preview       # 预览通道，只检查
tvctl update --channel preview               # 预览通道，安装
tvctl update --channel preview --force       # 重装当前预览版
```

`stable` 只使用 GitHub `/releases/latest`（不含预发布版）；`preview` 会读取发布列表，
选择非草稿、有资产且语义化版本最高的发布，因此包含 `-preview/-rc/-beta` 版本。

`tvctl update` 只接受 GitHub Release 的下载地址，并使用 `checksums.txt`
（或 GitHub 资产 digest）校验 SHA-256。设置 `GITHUB_TOKEN` 可避免 API 限流。

也可以写入配置或环境变量：

```yaml
update_channel: preview
```

```bash
export TVCTL_UPDATE_CHANNEL=preview
```

优先级：`update --channel` > `TVCTL_UPDATE_CHANNEL` > `update_channel` 配置 > `stable`。

开发调试可本地 `go build -o tvctl .`，但这不是安装方式。

## 快速开始

```bash
# 查看 tvctl 自身版本（不需要电视）
./tvctl -V
./tvctl self-version

# 查看状态
./tvctl -host 192.168.6.145 status

# 暂停 / 继续
./tvctl -host 192.168.6.145 pause
./tvctl -host 192.168.6.145 play

# JSON 输出（脚本用）
./tvctl -host 192.168.6.145 -json status

# 探测端口、版本和能力
./tvctl -host 192.168.6.145 doctor

# 可选：配置 ADB；没有 adb 时可加 --download
./tvctl adb setup
./tvctl adb status

# 搜索（中文无需手动编码）。ADB 可用时返回可播放结果列表
./tvctl -host 192.168.6.145 search 犬夜叉

# 按搜索结果序号播放（序号来自 search 输出）
./tvctl -host 192.168.6.145 play-result index 1

# 或直接按关键字搜索并播放；多个匹配时会询问序号
./tvctl -host 192.168.6.145 play-result keyword 犬夜叉

# 没有 ADB 时，仍可按行列模拟遥控器
./tvctl -host 192.168.6.145 play-result 2 3

# 只看按键序列/选中项，不真的操作电视
./tvctl -host 192.168.6.145 play-result 2 3 --dry-run

# 刷新播放页
./tvctl -host 192.168.6.145 refresh player
```

没有电视时用 Go mock（源码仓库开发时；`go:embed`，文件名即路径）：

```bash
go run ./cmd/tvbox-mock --port 19978
# 另开终端
./tvctl -host 127.0.0.1 -port 19978 status
./tvctl -host 127.0.0.1 -port 19978 pause
```

新增接口时在 `mock/data/` 加同名 JSON；动作变体放
`mock/data/action/<do>[/<type>].json`，详见 `mock/README.md`。

## 配置文件

默认读取：

```
$HOME/tvbox-cli/config.yaml
```

用 `-c` 指定其他文件：

```bash
./tvctl -c ./config.yaml status
./tvctl -c ~/tvbox-cli/office.yaml status
```

示例：

```yaml
host: 192.168.6.145
port: 9978
version: 5.9.0
timeout: 5s
json: false
update_channel: stable

adb:
  enabled: true
  path: adb
  host: 192.168.6.145
  port: 5555
  serial: ""
  timeout: 10s
  wait: 800ms
```

| 键 | 类型 | 说明 |
|---|---|---|
| `host` | string | 电视 IP 或主机名；也可写 `http://ip:port` |
| `port` | int | 固定端口；省略或 0 表示扫描 9978–9998 |
| `version` | string | 强制 App 版本，例如 `5.6.3`；跳过运行时探测 |
| `timeout` | duration | HTTP 请求超时，例如 `5s` |
| `json` | bool | 是否默认输出 JSON |
| `update_channel` | string | 自更新通道：`stable`（默认）或 `preview` |
| `adb.enabled` | bool | 是否启用 ADB；默认 `false` |
| `adb.path` | string | `adb` 可执行文件或所在目录；默认 `adb`（从 PATH 查找） |
| `adb.host` | string | ADB 电视 IP；省略时使用顶层 `host` |
| `adb.port` | int | ADB 网络调试端口，默认 `5555` |
| `adb.serial` | string | 指定设备序列号（USB 调试时用）；设置后不再执行 `adb connect` |
| `adb.timeout` | duration | 单条 adb 命令超时，默认 `10s` |
| `adb.wait` | duration | 搜索/点击后等待 UI 的时间，默认 `800ms` |

规则：

- 默认配置文件不存在时忽略；用 `-c` 显式指定但文件不存在会报错。
- 优先级：默认值 < 配置文件 < `TVBOX_HOST` / `TVCTL_UPDATE_CHANNEL` 环境变量 < 命令行参数。
- 配置文件是简单 YAML，支持顶层键、`adb:` 嵌套组、`#` 注释和可选引号；未知键会报错。
- 也接受扁平写法 `adb.enabled: true`、`adb.path: ...`。
- 命令行可用 `-json=false` 覆盖配置里的 `json: true`。

## 命令行参数

| 参数 | 说明 |
|---|---|
| `-c, --config PATH` | 配置文件；默认 `$HOME/tvbox-cli/config.yaml` |
| `-host HOST` | 电视 IP；也可用 `TVBOX_HOST` 环境变量 |
| `-port PORT` | 固定端口；默认扫描 9978–9998 |
| `-version VER` | 强制 App 版本，例如 `5.6.3` |
| `-timeout DUR` | 请求超时，默认 `5s` |
| `-json[=BOOL]` | JSON 输出；`-json=false` 强制人类可读输出 |
| `-V, --cli-version` | 显示 tvctl 自身版本（不需要 `-host`） |
| `-h, --help` | 帮助 |

参数写在命令之前，例如：

```bash
./tvctl -c config.yaml -json status
./tvctl -host 192.168.6.145 -version 5.6.3 status
```

## 命令

| 命令 | 说明 |
|---|---|
| `status` | 读取当前播放快照；无会话时正常返回 |
| `play` / `pause` / `stop` | 控制并校验状态 |
| `prev` / `next` | 上一集 / 下一集；校验 URL 或集名变化 |
| `repeat` | 切换循环模式；发送即返回，无快照可校验 |
| `replay` | 重播；校验进度/URL 变化 |
| `toggle` | 根据当前状态播放/暂停 |
| `search <word> [--no-adb]` | 电视端搜索；ADB 可用时返回可播放结果列表 |
| `play-result row <row> <col>` | 按 1 基行列模拟方向键并点 OK |
| `play-result keyword <text>` | 搜索关键字并选片；多个匹配会询问序号 |
| `play-result index <n>` | 按上一次 `search` 的序号播放 |
| `play-result <row> <col>` | `row` 的兼容写法 |
| `play-result <n>` | `index` 的兼容写法（单个数字） |
| `adb status` | 查看 adb 路径、版本、设备和连接状态 |
| `adb setup [--download]` | 配置/连接 ADB 并可写入配置文件 |
| `adb download [--dir DIR] [--force] [--save]` | 下载 Google platform-tools 中的 adb |
| `adb connect` / `adb devices` | 连接/列出 ADB 设备 |
| `adb ui` | 输出当前可点击 UI 元素，便于排查结果解析 |
| `refresh <target> [path] [siteKey]` | 刷新 `home/live/detail/player/category/danmaku/subtitle` |
| `danmaku <text>` | 在当前播放会话发弹幕 |
| `doctor`（别名 `caps`、`capabilities`） | 端口、App 版本、能力矩阵 |
| `version` | TVBox App 版本与端口 |
| `self-version`（别名 `cli-version`） | tvctl 自身版本、schema、Go 版本；不需要 `-host` |
| `update [--check] [--force] [--channel stable\|preview]` | 从 GitHub Release 检查/安装指定通道；不需要 `-host` |
| `help [command]` | 帮助 |

`play-result` 的行列和序号都从 1 开始。

| 参数 | 说明 |
|---|---|
| `--choice N` | 关键字模式直接选第 N 个，避免交互提问 |
| `--start-row N` | 行列模式假定当前焦点在第 N 行，默认 `1` |
| `--start-col N` | 行列模式假定当前焦点在第 N 列，默认 `1` |
| `--right-first` | 行列模式先左右移动，再上下移动 |
| `--down-first` | 行列模式先上下移动，再左右移动（默认） |
| `--delay DUR` | 每个按键间隔，默认 `200ms`；设 `0` 最快 |
| `--dry-run` | 只输出按键序列/选中项，不实际点击 |
| `--no-adb` | 强制使用 `/remote/key`，不启动 ADB |

模式规则：

- `adb.enabled: true` 且设备真实可用时，行列模式用 `adb shell input keyevent`，
  否则自动回退到 `/remote/key`。
- `keyword` 和 `index` 模式必须能读取 UI，因此必须有可用 ADB。
- `keyword` 有多个匹配且 stdin 是终端时会询问序号；非交互环境返回
  `needs_choice: true` 和结果列表，之后用 `--choice N` 重新执行。
- 点击结果或按 OK 后，CLI 会等待 `/media` 出现播放会话；如果停在详情页，
  会尝试点击“播放”类按钮，再退化为发送 DPAD_CENTER。确认结果在 `verified`。

ADB 初始化：

```bash
# 已经有 adb：自动检测、连接、写回配置
./tvctl adb setup --host 192.168.6.145

# 机器上没有 adb：下载 platform-tools 并配置
./tvctl adb setup --host 192.168.6.145 --download

# 只下载到默认目录 $HOME/tvbox-cli/adb
./tvctl adb download --save

# 排查
./tvctl adb status
./tvctl adb devices
./tvctl adb ui
```

## 稳定 JSON 契约

JSON 输出跟随 **CLI 自己的版本**，不跟随 TVBox App 版本。内部适配由插件完成，
外部消费方只依赖以下字段：

- `schema_version`：JSON 契约版本，当前 `1.0`；破坏性变更才会升主版本。
- `cli_version`：CLI 版本，例如 `0.0.1`。

顶层结构固定包含 `schema_version`、`cli_version`、`ok`、`command`、`data`、`error`。
成功时 `error` 为 `null`；失败时 `data` 为 `null`。

成功：

```json
{
  "schema_version": "1.0",
  "cli_version": "0.0.1",
  "ok": true,
  "command": "status",
  "data": {
    "active": true,
    "session": {
      "state": "playing",
      "state_code": 3,
      "playing": true,
      "position_ms": 1661198,
      "duration_ms": 3905963,
      "progress": 0.425,
      "speed": 1.0,
      "title": "Doctor X：白色黑手党时代",
      "episode": "S01E09.mp4",
      "url": "http://...",
      "artwork": "https://..."
    }
  },
  "error": null
}
```

失败：

```json
{
  "schema_version": "1.0",
  "cli_version": "0.0.1",
  "ok": false,
  "command": "status",
  "data": null,
  "error": {
    "code": "unsupported",
    "message": "tvbox: capability \"status\" is not supported on app version 5.6.3"
  }
}
```

### 各命令的 data 形状

| 命令 | data |
|---|---|
| `status` | `{"active": bool, "session": Session \| null}` |
| `play/pause/stop/prev/next/repeat/replay/toggle` | `{"action": string, "sent": bool, "verified": bool, "before": Session \| null, "after": Session \| null, "note": string}` |
| `search` | `{"word": string, "sent": true, "mode": "adb"\|"screen", "results": [Result], "note": string}` |
| `play-result` | `{"mode": string, "row": int, "col": int, "start_row": int, "start_col": int, "keys": [string], "keyword": string, "index": int, "selected": Result\|null, "results": [Result], "pressed_ok": bool, "verified": bool, "dry_run": bool, "needs_choice": bool, "delay_ms": int, "session": Session\|null, "note": string}` |
| `adb` | `{"enabled": bool, "path": string, "version": string, "host": string, "port": int, "target": string, "connected": bool, "devices": [{"serial": string, "state": string}], "config": string, "note": string}` |
| `adb ui` | `{"elements": [Result], "note": string}` |
| `refresh` | `{"target": string, "response": string}` |
| `danmaku` | `{"text": string, "sent": true}` |
| `doctor` | `{"host": string, "port": int, "app_version": string, "version_source": string, "detected_at": RFC3339 string, "capabilities": [{"name": string, "supported": bool, "adapter": string, "reason": string}]}` |
| `version` | `{"host": string, "port": int, "app_version": string, "version_source": string, "detected_at": RFC3339 string}` |
| `self-version` | `{"cli_version": string, "schema_version": string, "go_version": string, "goos": string, "goarch": string}` |
| `update` | `{"current_version": string, "latest_version": string, "channel": string, "up_to_date": bool, "updated": bool, "asset": string, "release_url": string, "note": string}` |

`Session` 字段固定为：
`state`、`state_code`、`playing`、`position_ms`、`duration_ms`、`progress`、
`speed`、`title`、`episode`、`url`、`artwork`。

`Result` 字段固定为：`index`、`text`、`bounds`、`x`、`y`。

说明：

- `state` 是字符串（`idle/buffering/paused/playing/ended/error/unknown`），
  `state_code` 保留原始数字。
- `verified` 才是动作是否真的生效；`sent` 只代表请求已发出。
- `search` 在 ADB 可用时 `mode=adb`，`results` 是 UI 中可点击的条目；
  不可用时 `mode=screen`，`results=[]`，结果只在电视屏幕上。
- `play-result` 假定焦点从第 1 行第 1 列开始，默认先按 `down` 再按 `right`，最后 `ok`。
  例如 `play-result 2 3` 发送 `down,right,right,ok`。
- 焦点顺序由电视端 UI 决定，不保证与视觉网格完全一致。可用
  `--start-row`、`--start-col` 校准起点，用 `--right-first` 改成先左右后上下，
  用 `--delay 300ms` 放慢慢速电视，用 `--dry-run` 先确认按键序列。
- 行列模式在 ADB 可用时走 `input keyevent`，否则回退 `/remote/key`；
  旧版本没有 `/remote/key` 且没有 ADB 时返回 `unsupported`（退出码 4）。
- `play-result keyword/index` 需要 ADB；`needs_choice: true` 时不会点击，
  用 `--choice N` 或 `play-result index N` 继续。
- `search` 会缓存最近一次 ADB 结果到配置目录的 `last-search.json`，
  供 `play-result index` 使用；缓存 30 分钟内有效。
- 无播放会话时 `status` 返回 `{"active": false, "session": null}`，退出码仍为 0。

## 退出码

| 退出码 | 含义 |
|---|---|
| `0` | 成功 |
| `1` | 一般错误（网络、服务端响应、插件契约等） |
| `2` | 参数/配置/命令错误 |
| `3` | 9978–9998 没有找到 TVBox 服务 |
| `4` | 当前 App 版本不支持该能力 |
| `5` | 动作已发送但状态未变化 |
| `6` | 控制动作需要播放会话 |
| `7` | 自更新失败（GitHub API、下载、校验或替换可执行文件） |
| `8` | ADB 不可用、设备未连接或 adb 命令失败 |

## 常见问题

**端口找不到（退出码 3）**

TVBox 的 HTTP 服务没有保活。把电视上的 TVBox 切到前台，或重新打开 App 后再试。
确认电视和电脑在同一局域网。

**`unsupported`（退出码 4）**

5.6.x 的 `/media` 恒为 `{}`、`do=control` 是静默空操作。确认版本后可强制覆盖：

如果是 `play-result` 报 `/remote/key is not available`，说明当前 TVBox
版本没有遥控器按键接口；可以启用 ADB 后用 `play-result keyword` 或
`play-result index`，或升级电视端 App。

```bash
./tvctl -host 192.168.6.145 -version 5.6.3 doctor
```

**ADB 不可用（退出码 8）**

先看状态：

```bash
./tvctl adb status
./tvctl adb devices
```

- `executable not found`：`./tvctl adb setup --download`，或
  `./tvctl adb download --save` 后检查 `adb.path`。
- `no device`：在电视上打开开发者选项和网络调试，确认 `adb.host`、`adb.port`，
  再执行 `./tvctl adb connect`。USB 调试时设置 `adb.serial`。
- `unauthorized`：在电视上确认 USB 调试授权弹窗。
- 能连接但结果不对：`./tvctl adb ui` 查看当前可点击元素；必要时调整`adb.wait`。

**`verify_failed`（退出码 5）**

服务端对未知动作/无播放会话也会回 `OK`。先 `status` 确认有会话，再重试。
`repeat` 没有可观察字段，只返回 `sent`，不会报 `verify_failed`。

**中文乱码**

CLI 已统一做 UTF-8 percent-encode，直接用中文参数即可：

```bash
./tvctl -host 192.168.6.145 search 犬夜叉
```

**想看详细能力**

```bash
./tvctl -host 192.168.6.145 doctor
```

会显示端口、App 版本、版本来源，以及 `status/control/key/search/refresh/danmaku`
各自由哪个适配器提供。

**`update` 失败**

- 先 `tvctl update --check` 或 `tvctl update --check --channel preview` 确认能访问 GitHub API。
- 设置 `GITHUB_TOKEN` 可避免未认证 API 限流。
- 预览通道会包含预发布版；如果只想用稳定版，删除 `update_channel` 或显式 `--channel stable`。
- 安装目录不可写时，请用有权限的位置或手动从 Releases 下载替换。
- 只接受 GitHub Release 资产；缺少 `checksums.txt` 时会拒绝安装。
