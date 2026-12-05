# tvbox-mock

Go-only fake TVBox server. Fixtures are embedded with `//go:embed data`, so the
mock is a single binary with no Python or external files.

## Run

```bash
go run ./cmd/tvbox-mock --port 19978
# or
go build -o tvbox-mock ./cmd/tvbox-mock
./tvbox-mock --port 19978
```

Then:

```bash
./tvctl -host 127.0.0.1 -port 19978 status
./tvctl -host 127.0.0.1 -port 19978 pause
./tvctl -host 127.0.0.1 -port 19978 next
```

## 文件名即路径

| 文件 | 路由 |
|---|---|
| `data/root.json` | `GET /` |
| `data/version.json` | `GET /version` |
| `data/action/search.json` | `POST /action` + `do=search` |
| `data/action/control/pause.json` | `POST /action` + `do=control&type=pause` |
| `data/action/refresh/home.json` | `POST /action` + `do=refresh&type=home` |
| `data/media/playing.json` | `/media` 当前状态快照 |

新增普通接口：直接在 `data/` 下加同名 JSON，例如：

```
data/parse.json      -> /parse
data/proxy/cache.json -> /proxy/cache
```

新增动作变体：在 `data/action/` 下按 `<do>[/<type>].json` 加文件。
找不到精确变体时依次回退到 `action/<do>.json`、`action.json`；
全部缺失时仍返回 `OK`，模拟 TVBox 的静默行为。

## 路由文件格式

```json
{
  "status": 200,
  "headers": {
    "Content-Type": "text/plain; charset=utf-8",
    "X-TVBox-Version": "5.9.0"
  },
  "text": "OK",
  "body": {"any": "json"},
  "next": "media/next",
  "set": {"state": 3, "speed": 1.0}
}
```

- `status`：默认 200。
- `headers`：可选。
- `text`：返回纯文本；`body` 优先用于 JSON。
- `next`：动作成功后切换到 `media/` 下的另一个状态文件（不带 `.json`）。
- `set`：原地修改当前媒体快照的字段，例如暂停只改 `state/speed`，不丢进度。

## 媒体状态

`data/media/*.json` 是原始 `/media` 响应体，不是路由包装。默认初始状态为
`media/playing`。`Tick()` 会在 `state=3` 时按 `--tick`（默认 500ms）增加
`position`；暂停状态不变。

控制动作映射：

| 动作 | 效果 |
|---|---|
| `play` | `set state=3`，保留当前进度 |
| `pause` | `set state=2`，保留当前进度 |
| `stop` | `set state=0`，`/media` 返回 `{}`，底层快照保留 |
| `next` | 切到 `media/next`（S01E10） |
| `prev` | 切到 `media/playing` |
| `replay` | 切到 `media/replay`（position=0） |
| `repeat` | 不变 |

## 版本探测

`data/root.json` 同时设置 `X-TVBox-Version: 5.9.0` 响应头和 `version` 字段，
因此 `HeaderVersionProbe` / `HTMLVersionProbe` 都能识别为 5.9.0。
`data/version.json` 预留给未来的 `/version` 探测插件。

## 测试

```bash
go test ./mock
```
