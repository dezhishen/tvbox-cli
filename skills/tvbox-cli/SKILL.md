---
name: tvbox-cli
description: 使用 tvctl 远程控制电视上的 TVBox（FongMi）：查看播放状态、播放/暂停/切集、搜索、刷新、弹幕。包含仅 GitHub Release 安装、配置文件、稳定 JSON 契约、自更新、退出码与排障。
---

# tvbox-cli 使用指南

`tvctl` 通过 TVBox App 自带的 HTTP 服务（端口 9978–9998）控制电视播放。
不需要 adb，也不依赖外部采集站。

## 何时使用

- 查看电视当前播放的剧名、集名、进度、时长
- 播放 / 暂停 / 停止 / 上一集 / 下一集 / 重播
- 让电视端用当前源搜索、刷新页面、发送弹幕
- 在脚本里消费稳定的 JSON 输出
- 排查端口、版本兼容或“返回 OK 但没生效”的问题

不适用：选片、读取搜索结果列表、投屏、模拟遥控器。搜索结果只显示在电视屏幕上。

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
tvctl update --check   # 只检查
tvctl update           # 下载压缩包、校验并解压替换当前可执行文件
```

`tvctl update` 只接受 GitHub Release 的下载地址，并使用 `checksums.txt`
（或 GitHub 资产 digest）校验 SHA-256。设置 `GITHUB_TOKEN` 可避免 API 限流。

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

# 搜索（中文无需手动编码）
./tvctl -host 192.168.6.145 search 犬夜叉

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
```

| 键 | 类型 | 说明 |
|---|---|---|
| `host` | string | 电视 IP 或主机名；也可写 `http://ip:port` |
| `port` | int | 固定端口；省略或 0 表示扫描 9978–9998 |
| `version` | string | 强制 App 版本，例如 `5.6.3`；跳过运行时探测 |
| `timeout` | duration | 请求超时，例如 `5s`、`1500ms` |
| `json` | bool | 是否默认输出 JSON |

规则：

- 默认配置文件不存在时忽略；用 `-c` 显式指定但文件不存在会报错。
- 优先级：默认值 < 配置文件 < `TVBOX_HOST` 环境变量 < 命令行参数。
- 配置文件是扁平 YAML，支持 `#` 注释和可选引号；未知键会报错。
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
| `search <word>` | 电视端搜索；结果只在电视屏幕 |
| `refresh <target> [path] [siteKey]` | 刷新 `home/live/detail/player/category/danmaku/subtitle` |
| `danmaku <text>` | 在当前播放会话发弹幕 |
| `doctor`（别名 `caps`、`capabilities`） | 端口、App 版本、能力矩阵 |
| `version` | TVBox App 版本与端口 |
| `self-version`（别名 `cli-version`） | tvctl 自身版本、schema、Go 版本；不需要 `-host` |
| `update [--check] [--force]` | 从 GitHub Release 检查/安装最新版；不需要 `-host` |
| `help [command]` | 帮助 |

## 稳定 JSON 契约

JSON 输出跟随 **CLI 自己的版本**，不跟随 TVBox App 版本。内部适配由插件完成，
外部消费方只依赖以下字段：

- `schema_version`：JSON 契约版本，当前 `1.0`；破坏性变更才会升主版本。
- `cli_version`：CLI 版本，例如 `0.1.0`。

顶层结构固定包含 `schema_version`、`cli_version`、`ok`、`command`、`data`、`error`。
成功时 `error` 为 `null`；失败时 `data` 为 `null`。

成功：

```json
{
  "schema_version": "1.0",
  "cli_version": "0.1.0",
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
  "cli_version": "0.1.0",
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
| `search` | `{"word": string, "sent": true, "note": "results are shown on the TV screen"}` |
| `refresh` | `{"target": string, "response": string}` |
| `danmaku` | `{"text": string, "sent": true}` |
| `doctor` | `{"host": string, "port": int, "app_version": string, "version_source": string, "detected_at": RFC3339 string, "capabilities": [{"name": string, "supported": bool, "adapter": string, "reason": string}]}` |
| `version` | `{"host": string, "port": int, "app_version": string, "version_source": string, "detected_at": RFC3339 string}` |
| `self-version` | `{"cli_version": string, "schema_version": string, "go_version": string, "goos": string, "goarch": string}` |
| `update` | `{"current_version": string, "latest_version": string, "up_to_date": bool, "updated": bool, "asset": string, "release_url": string, "note": string}` |

`Session` 字段固定为：
`state`、`state_code`、`playing`、`position_ms`、`duration_ms`、`progress`、
`speed`、`title`、`episode`、`url`、`artwork`。

说明：

- `state` 是字符串（`idle/buffering/paused/playing/ended/error/unknown`），
  `state_code` 保留原始数字。
- `verified` 才是动作是否真的生效；`sent` 只代表请求已发出。
- `search` 不返回结果列表；结果在电视屏幕上。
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

## 常见问题

**端口找不到（退出码 3）**

TVBox 的 HTTP 服务没有保活。把电视上的 TVBox 切到前台，或重新打开 App 后再试。
确认电视和电脑在同一局域网。

**`unsupported`（退出码 4）**

5.6.x 的 `/media` 恒为 `{}`、`do=control` 是静默空操作。确认版本后可强制覆盖：

```bash
./tvctl -host 192.168.6.145 -version 5.6.3 doctor
```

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

会显示端口、App 版本、版本来源，以及 `status/control/search/refresh/danmaku`
各自由哪个适配器提供。

**`update` 失败**

- 先 `tvctl update --check` 确认能访问 GitHub API。
- 设置 `GITHUB_TOKEN` 可避免未认证 API 限流。
- 安装目录不可写时，请用有权限的位置或手动从 Releases 下载替换。
- 只接受 GitHub Release 资产；缺少 `checksums.txt` 时会拒绝安装。
