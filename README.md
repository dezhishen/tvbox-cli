# TVBox 远程控制 SDK

Go 实现。核心事实：电视上的 FongMi TVBox 自带 HTTP 服务（端口 9978 起），
**播放状态与控制都能走 HTTP**，不需要外部采集站。旧 Python 参考实现已移除。
ADB 是可选增强：开启后能读取搜索结果、按关键字/序号选片；不开启仍可用
`/remote/key` 模拟方向键。

## 先读哪份

| 文件 | 用途 |
|---|---|
| `skills/tvbox-cli/SKILL.md` | **CLI 使用指南**：配置文件、命令、稳定 JSON、退出码、排障 |
| `SPEC.md` | 接口契约：端点、参数、返回值、状态码、坑。**唯一事实源** |
| `ARCHITECTURE.md` | 架构：分层、值对象、错误模型、验证策略、MCP 工具映射、目录建议 |
| `GO-DESIGN.md` | Go 设计说明；实际实现见 `tvbox/`、`adapters/v5x`、`cli/`、根目录 `main.go` |
| `mock/README.md` | Go embed mock：文件名即路径、状态快照、扩展方式 |
| `cmd/tvbox-mock` | 本地假电视（`go run ./cmd/tvbox-mock`） |

## Go CLI（tvctl）

安装只允许从 GitHub Releases 下载：

https://github.com/dezhishen/tvbox-cli/releases

发布制品是压缩包，包含 `tvctl`、`SKILL.md` 和 `LICENSE`（不含 mock）：

```bash
curl -fL -O \
  https://github.com/dezhishen/tvbox-cli/releases/latest/download/tvctl_linux_amd64.tar.gz
curl -fL -O \
  https://github.com/dezhishen/tvbox-cli/releases/latest/download/checksums.txt
sha256sum -c checksums.txt --ignore-missing
tar -xzf tvctl_linux_amd64.tar.gz
sudo install -m 0755 tvctl /usr/local/bin/tvctl

# 查看 tvctl 自身版本
./tvctl -V
./tvctl self-version

# 自更新（只从 GitHub Release 下载并解压/校验）
./tvctl update --check
./tvctl update
./tvctl update --check --channel preview
./tvctl update --channel preview

# 使用
./tvctl -host 192.168.6.145 status
./tvctl -host 192.168.6.145 pause
./tvctl -host 192.168.6.145 -json status
./tvctl -host 192.168.6.145 doctor

# 可选：配置 ADB；没有 adb 时加 --download
./tvctl adb setup --host 192.168.6.145
./tvctl -host 192.168.6.145 search 犬夜叉
./tvctl -host 192.168.6.145 play-result index 1
./tvctl -host 192.168.6.145 play-result keyword 犬夜叉

# 配置文件（默认 $HOME/tvbox-cli/config.yaml）
cat > ~/tvbox-cli/config.yaml <<'YAML'
host: 192.168.6.145
timeout: 5s
json: false
update_channel: stable
adb:
  enabled: true
  path: adb
  host: 192.168.6.145
  port: 5555
YAML
./tvctl status
./tvctl -c ./other.yaml status
```

`update --channel preview` 会把预发布版纳入候选；稳定通道仍只看 GitHub `/releases/latest`。
也可在配置中写 `update_channel: preview`，或用环境变量 `TVCTL_UPDATE_CHANNEL=preview`。

开发调试可本地 `go build -o tvctl .`，但这不是安装方式。
`main` 分支推送会触发 GitHub Actions 的 `build` workflow，交叉编译并上传
压缩包 Actions Artifacts（含 `tvctl`、`SKILL.md`、`LICENSE`、`checksums.txt`，
不含 mock）。完整命令、配置优先级和 JSON 字段见 `skills/tvbox-cli/SKILL.md`。

## 本地 Mock（Go embed，五分钟上手）

mock 使用 `//go:embed data`，文件名即路径，不需要 Python：

```bash
# 启动假电视
go run ./cmd/tvbox-mock --port 19978

# 另开终端
./tvctl -host 127.0.0.1 -port 19978 status
./tvctl -host 127.0.0.1 -port 19978 pause
./tvctl -host 127.0.0.1 -port 19978 next
./tvctl -host 127.0.0.1 -port 19978 play-result 2 3 --dry-run
```

新增普通接口：在 `mock/data/` 下加同名 JSON；动作变体放
`mock/data/action/<do>[/<type>].json`。详见 `mock/README.md`。

作为库用：

```go
import (
    tvbox "github.com/dezhishen/tvbox-cli/tvbox"
    "github.com/dezhishen/tvbox-cli/adapters/v5x"
)

registry := tvbox.NewRegistry()
if err := v5x.Register(registry); err != nil { return err }
client, err := tvbox.New(tvbox.Options{Host: "192.168.6.145"}, registry)
if err != nil { return err }

session, err := client.Status(ctx) // nil, nil 表示当前无播放会话
if err != nil { return err }
if session != nil {
    fmt.Println(session.Title, session.Episode, session.Progress)
}
```

## 必须知道的四件事

1. **`control` 返回 OK 不代表生效**。服务端无播放会话或未知 type 时静默返回 `OK`。
   一定要用 `/media` 复核（`state=2` 且 position 冻结 = 真暂停）。
2. **中文参数必须 percent-encode**（UTF-8）。NanoHTTPD 按 ISO-8859-1 解码，否则乱码。
3. **端口是 9978–9998 里第一个空闲的**，而且服务没有保活。端口不通 = App 不在前台/服务没起，
   HTTP 层救不回来，只能让电视端把 App 打开。
4. **`/media` 返回 `{}` 是正常状态**（首页、详情页、没在播），不是错误。

## 已验证的事实（真机，2026-12-01）

```
$ ./tvctl -host 192.168.6.145 status
playing  27:41 / 1:05:05  Doctor X：白色黑手党时代  S01E09.mp4

# pause 后：paused，position 冻结
# play  后：playing，position 继续增长
```

搜索（`do=search`）实测能把电视切到 `CollectActivity`，按源分组列出结果（小雅、比特、盘她、荐片、优汐、光影等）。
用户报“第 x 行第 y 列”时，用 `play-result x y` 通过 `/remote/key` 模拟方向键并点 OK；
它按 UI 焦点顺序移动，不是像素坐标点击。启用 ADB 后，搜索会返回可点击结果，
可用 `play-result index N` 或 `play-result keyword 关键字`；多个匹配会询问序号。
没有 ADB 且旧版本没有 `/remote/key` 时才返回 `unsupported`。

## 如果要做成 MCP

按 `ARCHITECTURE.md` §10 的工具落：

```
tv_status()                       -> PlaybackSession | null
tv_control(action, verify=true)   -> {ok, before, after}
tv_search(word)                   -> {sent: true, mode, results?}
tv_play_result(row/col|keyword|index) -> {selected?, verified, needsChoice?}
tv_refresh(target, path?, siteKey?) -> {ok}
tv_danmaku(text)                  -> {ok}
```

工具描述里写明「`ok` 以状态校验为准」、「无 ADB 时搜索结果只在电视屏幕上」、
「有 ADB 时 `play-result` 依赖 UI 可点击节点与焦点顺序」。

## 用别的语言重写时

`SPEC.md` 的表格就是全部，没有隐藏魔法。Go 实现位于 `tvbox/`（核心）、
`adapters/v5x`（版本适配）、`cli/`（命令与 JSON 契约）和根目录 `main.go`。
迁移时值得保留的三块：

- `discover()`：逐端口 `GET /`
- `status()`：`/media` → 归一化（artist 当 episode、duration=0 不除零）
- `control()`：白名单校验 + 发完轮询校验
