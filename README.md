# HamRadioPanel 2.0.0



## 一 功能

1. 管一个已经开着的 Minecraft 服务端：启动、停止、重启、看进程内存与运行时长。
2. 收发服务器指令，结果写进日志；可存常用指令。
3. 看在线玩家，选中后看挖掘、击杀、行走、合成等统计。
4. 模组列表开关：把 `.jar` 改名成 `.jar.disabled` 或改回来。
5. 世界备份：新建、恢复、删除，恢复前自动再备一次。
6. 改 `server.properties` 的常用键值，保留其余行。
7. 地图页：显示服务器二维地图和所有气象卫星 SDR 站点，点站点可发监听指令。

界面上没有任何网页元素，也不再占用 8620 端口。

## 二 用法

### 2.1 放置

把 `HamRadioPanel.exe` 放进服务端根目录，也就是 `fabric-server-launch.jar`、`start.bat`、`mods/` 所在的那一层，双击运行。

面板按 exe 所在目录认服务端，所以放在别处会认不到脚本和 jar。

### 2.2 控制台

* 启动 / 停止 / 重启：优先用目录里的 `start.bat`，没有脚本就直接 `java -jar` 拉起服务端 jar。
* 立即备份：把世界打包进 `panel-backups/`。
* 打开目录：资源管理器打开服务端根目录。
* 重新检测：重扫脚本、jar、Java、端口。
* 退出面板：服务器还在跑会先问一句，确认后连服务端一起停。
* 命令框 + 发送：走 RCON（服务端开了 `enable-rcon` 时），没开就走服务端标准输入。
* 常用指令下拉：选中即填入命令框。

### 2.3 玩家

只列当前在线的玩家。点一个名字，右侧显示 UUID、本次在线时长、总游戏时长、挖掘 / 放置 / 击杀 / 死亡 / 行走 / 合成 / 拾取，以及常挖的前几类方块。数据来自 `world/stats`。

### 2.4 模组

列出 `mods/` 里所有文件，`\[开]` / `\[关]` 表示是否生效。选中后点「启用 / 禁用」切换，右侧显示文件、modid、版本、环境（`仅客户端` 会标出来）。

### 2.5 备份

列表显示文件名、大小、时间、备注。新建 / 恢复 / 删除都在这一页。恢复会先自动备份当前世界，再解包覆盖。

### 2.6 属性

五行常用键：`motd`、`max-players`、`online-mode`、`difficulty`、`pvp`。保存只改这几行，其余注释和键值原样保留，重启服务端后生效。

### 2.7 地图

左侧画布画地图与站点，右侧列表是全部站点。

* 画布上有底图就铺底图，没有底图就按导出文件里的 `bounds` 画坐标网格，站点仍然按真实 X / Z 落点。
* 站点圆点：绿色待命，蓝色正在收（`streaming` / `recording` / `rx`），灰色离线，黄色是当前选中。
* 点圆点或列表项，右侧显示坐标、维度、卫星、频率、增益、状态、操作员。
* 「监听」把一条服务器指令发给模组，默认模板 `wxsat listen {station}`，可在页面上改，点「保存模板」写进 `panel-state.json`。
* 「刷新」重读导出文件；页面开着时每 5 秒自动重读一次。

## 三 地图页的数据来源

### 3.1 检测

面板先看 `mods/` 里有没有 `hamradio\_wxsat`（文件名带 `wxsat` 也算）。没有就把本页的列表、监听、打开导出目录全部置灰，只留一句提示。有模组但没有导出文件，也置灰，并提示去生成导出文件。

### 3.2 导出文件位置

按顺序找第一个存在的：

1. `config/hamradio-wxsat/panel-export.json`（模组自己写的位置）
2. `config/hamradio\_wxsat/panel-export.json`
3. `panel-export.json`
4. `wxsat-export.json`

### 3.3 字段

```json
{
  "updated": "2026-12-27T20:00:00Z",
  "dimension": "minecraft:overworld",
  "mapPng": "panel-map.png",
  "bounds": { "x0": -2048, "z0": -2048, "x1": 2048, "z1": 2048 },
  "stations": \[
    {
      "id": "st\_tower",
      "name": "塔顶站",
      "x": 128.5, "z": -64.0, "y": 98,
      "dimension": "minecraft:overworld",
      "satellite": "NOAA-19",
      "freqHz": 137100000,
      "gain": 24,
      "state": "idle",
      "player": "BA3MCP"
    }
  ]
}
```

* `mapPng`：相对导出文件所在目录，或绝对路径。只认 PNG，按 `bounds` 拉伸铺满画布。
* `bounds`：`x0 / z0` 是地图左上角对应的世界坐标，`x1 / z1` 是右下角。MC 里北是 -Z，所以 Z 小的在上方。
* `stations\[].state`：`idle`、`streaming`、`recording`、`rx`、`offline`，只有前四个里的 `streaming` / `recording` / `rx` 画蓝色。

## 四 配置文件

首次运行在服务端目录生成 `panel-state.json`：

|键|含义|
|-|-|
|`startScript`|指定启动脚本，空则用自动检测到的|
|`jar`|指定服务端 jar|
|`backupKeep`|备份保留份数，默认 7|
|`presets`|控制台常用指令|
|`autoRestart`|崩溃后自动重启|
|`listenCommand`|地图页监听指令模板，支持 `{station}` 与 `{name}`|
|`tasks`|定时任务（本版仍从文件读，界面不编辑）|

另生成 `panel-audit.log`，记录每条手动发出的指令和时间。

## 五 限制

1. 本版在 Linux 上交叉编译，只验证了 `go build` 通过，没有在真实 Windows 上跑过界面。
2. 地图页不自己解析 `.mca` 区域文件，也不做音频解码：底图和站点都由 `hamradio\_wxsat` 1.1.0 起的导出功能写，路径 `config/hamradio-wxsat/`。模组没装或没导出，本页就只能置灰。
3. 「监听」发的是服务器指令，声音还是在游戏里听，面板不播音频。
4. 定时任务仍然是文件配置，界面只显示任务数与自动重启开关。
5. 窗口是固定尺寸，随系统缩放会等比放大，不跟随拖拽调整大小。
6. RCON 未开启时，指令走服务端标准输入，服务端没运行就发不出去。

## 六 构建

```bash
cd src
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w" -o HamRadioPanel.exe .
```

Go 1.23 及以上。零外部依赖，只调 `user32` / `gdi32` / `comctl32` / `shell32` / `ole32`，因此不需要 syso 里的 walk 清单。

## 七 变更

相对 1.0.1：

* 去掉本地 HTTP 服务与浏览器界面，改成原生窗口，不再占端口。
* 五个页签原样保留：控制台、玩家、模组、备份、属性。
* 新增地图页：PNG 底图 + 站点分布 + 点击监听，未装附属整页置灰。
* 子进程一律隐藏控制台，不会再弹黑窗。
* 版本号 2.0.0。

