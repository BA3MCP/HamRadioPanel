# HamRadioPanel

服务端开着的时候，你真正想干的就四件事：看它有没有报错、把卡住的人处理掉、装个新 Mod、开荒前备个份。这四件事现在都在一个网页里，双击一个 7 MB 的 exe 就有。

- **零配置**：丢进服务端根目录就行，认你自己的 `start.bat`，不要求你填路径、不改你的脚本
- **六页**：控制台、玩家、Mod、备份、定时、自检
- **不闪黑框**：后台的 `tasklist`、`reg`、`java -version` 全部隐藏窗口执行
- **不给外网开门**：只监听 `127.0.0.1`
-源码 Apache-2.0

## 存放

把 `HamRadioPanel.exe` 直接丢进服务端根目录，和 `start.bat`、`fabric-server-launch.jar`、`mods`、`world` 放在一起。它按自己所在目录找工作，不读别处的配置。

```
服务端根目录/
├─ HamRadioPanel.exe   ← 放这里
├─ start.bat           ← 你原来的启动脚本，面板会直接用它
├─ server.properties
├─ mods/
└─ world/
```

## 开始

1. 双击 `HamRadioPanel.exe`。不会弹黑框，几秒后浏览器自动打开 `http://127.0.0.1:8620`。
2. 面板自己认出三件事：目录里的 `start.bat`、服务端 jar、Java 25。认出来就能直接点「启动」。
3. 点「启动」= 在服务端目录里执行你的 `start.bat`，日志实时刷进控制台页。要停就点「停止」，它先发 `stop` 让服务端正常关，45 秒还没退才强杀。

浏览器没自动弹，就自己开 `http://127.0.0.1:8620`。8620 被占了会自动往后顺延（8621、8622…），当前地址在 `panel.log` 里也有。

再双击一次 exe 不会开第二个面板，会直接把已经在跑的那个页面打开。

面板自己在后台跑的那些命令（`tasklist` 读内存、`reg query` 找 Java、`java -version` 认版本、`taskkill` 收进程）全部在隐藏窗口里执行，你不会再看到黑框一闪而过。1.0.1 修的就是这个：以前每次刷新内存占用都会弹一个 `C:\\\\\\\\Windows\\\\\\\\System32\\\\\\\\tasklist.exe` 窗口。

## 六页功能

**控制台**
启动 / 重启 / 停止 / 强制结束。下面是实时日志，关键字自动上色（ERROR 红、WARN 黄）。命令输入框回车即发，不用加 `/`；上面一排是预设命令按钮（`time set day`、`weather clear`、`save-all flush`、`list`），想换成自己的常用命令改 `panel-state.json` 里的 `presets`。

**玩家**
左边在线玩家点名字，右边出详情：本次在线多久、累计游戏时间、破坏方块数、放置方块数（标了 ≈）、击杀生物、死亡次数、行走距离、合成 / 拾取 / 损坏工具，以及挖得最多的五类方块、杀得最多的五种生物。底部可以直接给 OP / 收回 OP。
数据来自 `world/stats/<uuid>.json` 和 `usercache.json`，面板只读，不改存档。

**Mod**
列出 `mods` 里所有 jar：名称、modid、版本、客户端/服务端、大小。点「禁用」就是把文件名改成 `.jar.disabled`，不删文件，下次启动生效；「删除」是真删，会二次确认。右边能直接上传 jar。同一个 modid 出现两份会在名字后面标出来。

**备份**
填个备注（比如「开荒前」）点「开始备份」。流程是：`save-off` → `save-all flush` → 等日志真的出现这一次的 `Saved the game` → 打包 `world` 和 `config` → `save-on`。中间任何一步失败也会把 `save-on` 补回去，不会让存档一直停写。
备份文件在 `panel-backups/`，可以下载、删除、还原。还原会先把当前存档自动备份一份再覆盖，覆盖完按原来的运行状态决定要不要重新启动。保留份数默认 7，超出的自动删最旧的。

**定时**
支持五种：备份、重启、停止、执行命令、广播。周期三种：每天几点、每 N 小时、每 N 分钟。重启任务会先广播「30 秒后重启」「10 秒后重启」再真正重启。每条任务都记下次执行时间和上次结果。

**自检**
一次性体检：Java 版本够不够 25、启动方式走脚本还是 `java -jar`、`server.properties` 关键项、存档目录在不在、Mod 数量与 client-only 数量、hamradio 版本、服务端端口有没有被占、磁盘剩余。下面是 `server.properties` 常用项的编辑框（改完要重启服务端才生效），以及启动脚本 / jar 的手动指定、异常退出自动重启开关、面板密码。
密码默认空，面板只监听 `127.0.0.1`，别人从外网连不进来；要设密码就在这页填。

## 它写了哪些文件

都写在服务端根目录，删掉不影响服务端本身：

|文件|作用|
|-|-|
|`panel-state.json`|面板自己的状态：选的脚本、保留份数、预设命令、定时任务、密码|
|`panel.log`|面板启动与异常记录，浏览器打不开时先看它|
|`panel-audit.log`|谁在什么时候发了哪条命令（每行：时间、来源、命令）|
|`panel-backups/`|备份 zip|

`server.properties`、`mods`、`world` 只有你主动点保存/开关/删除/还原时才会动。

## 检测Java

顺序：`JAVA\\\\\\\_HOME` → 注册表（JavaSoft / Adoptium / Microsoft）→ `PATH` 里的 `java` → `Program Files` 下的常见 JDK 目录 → `.minecraft\\\\\\\\runtime` 里的运行时。每个候选都真跑一次 `java -version` 看主版本，优先 25。

**注意**：如果 `start.bat` 里写死了 java 路径（LittleSkin + authlib-injector 那一串），面板只负责执行这个 bat，bat 里用哪个 java 由 bat 决定。面板探测到的 Java 只在你选择「不用脚本、用 java -jar」时才真正参与启动。

## 协议

Apache License 2.0，和 hamradio 本体一致。`面板源码.zip` 里带完整 `LICENSE`，每个 `.go` 文件、前端页面的版权头都是：

```
Copyright 2026 BA3MCP
Licensed under the Apache License, Version 2.0
http://www.apache.org/licenses/LICENSE-2.0
```

自己改、自己用、二次分发都行；改过的文件按 2.0 的要求保留版权头并注明改了哪里。exe 的版本信息里也写了 `Copyright 2026 BA3MCP (Apache-2.0)`。

## 常见问题

**双击没反应**
看根目录有没有生成 `panel.log`。有就说明它跑起来了，只是浏览器没弹；手动开 `http://127.0.0.1:8620`。没有 `panel.log` 说明被 Windows 拦了，右键属性勾「解除锁定」，或杀软加白。

**Windows 提示「未知发布者」**
先跑 `安装证书.bat`（管理员）。跑完签名会显示为 BA3MCP 且受本机信任。还提示就点「更多信息 → 仍要运行」，SmartScreen 拦陌生文件是常态，装证书也不一定立刻放行。

**启动报 Java 版本低**
你选了「不用脚本」，而探测到的是 Java 11/17。要么在自检页把启动脚本选回 `start.bat`，要么装 Java 25。

**端口 25570 被占**
一般是上一次服务端没退干净。控制台点「强制结束」，或在自检页看「端口」那一项。

**想换面板端口**
关掉面板，改 `panel-state.json` 里的 `panelPort`，或者命令行 `HamRadioPanel.exe -port 9000`。

**面板关了服务器还在跑吗**
在。面板只是遥控器。「退出面板」只关面板本身，服务端进程照旧；要停服务器请先在控制台点「停止」。

## 卸载

删 `HamRadioPanel.exe`、`panel-state.json`、`panel.log`、`panel-audit.log`、`panel-backups/` 即可。服务端一个字节都不受影响。

