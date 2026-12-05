# TVBox（FongMi）HTTP 接口规格

面向「让别的程序控制电视端 TVBox」的契约文档。所有条目来自 5.9.0 源码
（`server/process/{Action,Media}.java`、`server/Server.java`）与真机实测
（X4 / Android 11 / `com.fongmi.android.tv` 5.9.0 & 5.8.9）。

---

## 1. 传输层

| 项 | 说明 |
|---|---|
| 协议 | HTTP/1.1，NanoHTTPD 实现 |
| 端口 | **9978–9998 动态**：`Server.start()` 从 9978 起逐个尝试，第一个占用成功的就是它 |
| 绑定 | 局域网 IP（`Util.getIp()`），需 App 获得「本机网络」权限 |
| 编码 | 查询/表单参数按 **ISO-8859-1** 解，中文必须 percent-encode 成 UTF-8 字节，否则乱码 |
| 鉴权 | 无 |
| 方法 | GET 带 query、POST 带 `application/x-www-form-urlencoded` 均可，行为一致 |
| 响应 | 纯文本，成功一般是 `OK`；`/media` 返回 JSON |

端口发现：对 `9978..9998` 依次 `GET /`，返回 200 即为服务端口。

## 2. 服务生命周期（重要）

- `Server.get().start()` 只在三处被调用：
  1. `BaseConfig.ensureLoaded()/loadConfig()`（App 启动、加载配置）
  2. `LocalConnectDialog`（扫码连接对话框打开）
  3. `PlaybackService` 建立播放会话时 `setService(this)`
- **没有任何保活/心跳**。App 进程存活 ≠ 端口在听；端口消失通常因为 App 被切后台或界面被销毁。
- 端口失效时 SDK 无法自救（不能从外部拉起 App，需要电视端操作或用 adb `am start`，后者不属于 HTTP 能力）。

## 3. `GET /media` — 播放快照

无播放会话（`Server.getService() == null` 或快照已释放）时返回 `{}`。

正常返回：

```json
{
  "state": 3,
  "speed": 1.0,
  "duration": 3905963,
  "position": 1661198,
  "url": "http://192.168.6.21:5678/d/.../S01E09.mp4?sign=...",
  "title": "Doctor X：白色黑手党时代",
  "artist": "S01E09.mp4",
  "artwork": "https://img3.doubanio.com/..."
}
```

字段：

| 字段 | 类型 | 说明 |
|---|---|---|
| `state` | int | 0 idle / 1 buffering / 2 paused / 3 playing / 4 ended / 5 error |
| `speed` | float | 播放速率，暂停时 0.0 |
| `duration` | ms | 总时长 |
| `position` | ms | 当前进度 |
| `url` | str | 实际播放地址（TVBox 自己解析出来的直链） |
| `title` | str | 剧名 |
| `artist` | str | 文件名/集名（TVBox 把文件名放这里） |
| `artwork` | str | 封面地址 |

实测语义：`state=3` 且 `position` 递增 = 正在播；`state=2` 且 `position` 不变 = 真暂停。

## 4. `POST /action` — 控制面

统一入口，`do` 决定动作：

### 4.1 `do=control`

| 参数 | 值 |
|---|---|
| `type` | `play` \| `pause` \| `stop` \| `prev` \| `next` \| `repeat` \| `replay` |

源码行为：`service == null` 或 `type` 为空时**直接 return**，仍然回 `OK`；
未知 `type` 也是静默忽略。所以：

> **返回 `OK` 不代表动作生效，必须用 `/media` 复核。**

### 4.2 `do=search`

| 参数 | 值 |
|---|---|
| `word` | 关键词（percent-encode） |

行为：发 `ServerEvent.search(word)`，由当前前台 Activity 订阅；电视界面会跳到
`CollectActivity`（聚合搜索结果页）/`SearchActivity`，用电视自己配置的源去搜。
没有任何返回体，只有 `OK`。

### 4.3 `do=refresh`

| 参数 | 值 |
|---|---|
| `type` | `home` \| `live` \| `detail` \| `player` \| `category` \| `danmaku` \| `subtitle` |
| `siteKey` | 可选，`type=home` 时指定源 |
| `path` | `type=danmaku/subtitle` 时的文件路径 |

返回：`type=home` 回 `home`，其余回 `OK`。

### 4.4 `do=danmaku`

| 参数 | 值 |
|---|---|
| `text` | 弹幕内容 |

无播放会话时静默无效。

### 4.5 未纳入 SDK 的动作（存在但慎用）

| do | 参数 | 行为 |
|---|---|---|
| `push` | `url` | 让电视直接播这个地址（绕过电视端选片） |
| `file` | `path` | 电视端打开本地文件：`.apk` 安装、字幕挂载、其他交给播放器 |
| `setting` | `text`, `name` | 打开设置项 |
| `cast` | `config`, `device`, `history` (JSON) | 跨设备投屏/同步 |
| `sync` | `type=history\|keep`, `mode=0/1/2`, `force=true`, `device`, `targets`, `config/configs` | 设备间同步观看记录与收藏 |

### 4.6 `POST /remote/key` — 遥控按键

用于从 HTTP 模拟电视遥控器。返回 JSON，不是纯文本。

| 参数 | 值 |
|---|---|
| `key` | `up` / `down` / `left` / `right` / `ok` / `back` / `menu` / `0`–`9` |
| `action` | `press`（默认）、`down`、`repeat`、`up`、`cancel` |
| `id` | 长按/取消时标识同一按键，非 `press` 动作需要 |

响应：

```json
{"accepted": true, "holding": false}
```

注意：

- 只能移动 UI 焦点，**没有触摸或 `x/y` 坐标接口**。
- 搜索结果、详情页等 UI 的焦点顺序由电视端决定，不是像素坐标。
- 旧版本可能没有该端点，表现为 404。

## 5. 其他端点（同一端口）

| 路径 | 用途 |
|---|---|
| `GET /` | Web 遥控面板（HTML，标题「影視」） |
| `GET /parse?url=` | 解析接口 |
| `/proxy`、`/cache`、`/file`、`/newFolder`、`/delFile`、`/delFolder` | 代理、缓存、文件管理 |

## 6. 兼容性

| App 版本 | `/media` | `do=control` | `/remote/key` | `do=search` |
|---|---|---|---|---|
| 5.6.3（2026-09 构建） | 恒 `{}` | 恒无效（静默） | 未适配 | 可用，界面跳转正常 |
| 5.8.9 | 正常 | 正常 | 正常 | 正常 |
| 5.9.0 | 正常 | 正常 | 正常 | 正常 |

`control` / `/media` 依赖 `PlaybackService` 实例，5.6.3 的 `Server` 没有
`setService` 相关实现，所以接口存在但永远是空操作。

## 7. 最小调用示例

```bash
# 状态
curl -s http://192.168.6.145:9978/media

# 暂停 / 继续
curl -s -X POST http://192.168.6.145:9978/action -d 'do=control' -d 'type=pause'
curl -s -X POST http://192.168.6.145:9978/action -d 'do=control' -d 'type=play'

# 搜索（中文必须 urlencode）
curl -s -X POST http://192.168.6.145:9978/action -d 'do=search' --data-urlencode 'word=犬夜叉'

# 刷新播放页
curl -s -X POST http://192.168.6.145:9978/action -d 'do=refresh' -d 'type=player'

# 模拟遥控器：下、右、右、OK
for key in down right right ok; do
  curl -s -X POST http://192.168.6.145:9978/remote/key -d "key=$key" -d 'action=press'
done
```

## 8. ADB 旁路（可选，不属于 TVBox HTTP 协议）

搜索结果的文本只存在于电视 UI，没有 HTTP 数据接口。CLI 可选通过 ADB 读取：

```bash
adb -s 192.168.6.145:5555 shell uiautomator dump /sdcard/window.xml
adb -s 192.168.6.145:5555 exec-out cat /sdcard/window.xml
adb -s 192.168.6.145:5555 shell input tap 400 370
adb -s 192.168.6.145:5555 shell input keyevent 23   # DPAD_CENTER
```

- 搜索结果来自 `<node clickable="true">` 及其子节点文本，按屏幕位置排序。
- ADB 只负责读取 UI 和点击/按键；搜索动作仍由 `do=search` 触发。
- 焦点顺序和可点击节点由 TVBox UI 决定，不是像素坐标点击。
- 多个匹配需要用户在 CLI 中确认序号；非交互环境返回候选列表。

