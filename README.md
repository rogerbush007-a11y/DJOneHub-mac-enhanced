# DJOneHub

> 把大疆第一代 4G 模块变成 Mac 上长期可用的实体 SIM 终端。

DJOneHub 是一个非官方开源项目。它通过模块已有的 USB 接口提供电话、短信、4G 网络、GPS、eSIM 与模块管理能力，不刷写或修改模块固件。日常功能运行在独立的 macOS SwiftUI App 中，由本机 Go 后台负责 USB/AT、网络与持久化存储，所有数据只保存在当前 Mac 上。

> **发布状态**
>
> - 最近公开发布的安装包为 **v1.2.10**（iPhone / iPad 网络唤醒）。
> - 当前源码在 v1.2.10 之后新增了：**本地 SQLite 持久化、SIM 区分与多卡会话、SIM/模块电话本导入导出、本地通讯录、通话提示音（等待音/接通提示/结束提示）**。这些功能需从当前源码构建安装包后使用，尚未包含在公开 Release 中。

## 功能概览

| 模块 | 当前能力 |
| --- | --- |
| 电话 | 拨号、接听、拒接、挂断、DTMF、静音、通话计时、来电系统提醒 |
| 通话记录 | 持久化到本机 SQLite，模块重插、后台重启、App 重开都不丢失；支持清空本地记录 |
| 通话提示音 | 等待音（呼出等待对方接听）、接通提示音、结束提示音，三项可分别开关 |
| 通话音频与录音 | 基于 MaVo 兼容的 UAC 音频路由；通话录音保存在本机；录音开始/结束登记元数据 |
| 短信 | 收取、发送、验证码预览、长短信重组、按「SIM + 对端号码」分会话、分页查看、发送状态显示 |
| 通讯录 | DJOneHub 独立本地通讯录；macOS 系统通讯录作为导入源；新建/编辑/删除；SIM 卡（SM）和模块（ME）电话本导入导出 |
| SIM 管理 | 以 ICCID 区分不同 SIM / eSIM Profile；显示当前活动 SIM；支持 SIM 别名；未知 SIM 不丢消息 |
| 4G 网络 | USB 4G、Wi-Fi 优先/4G 兜底、蜂窝策略开关、DHCP 自动修复、USB 网络诊断 |
| 连接模式 | Mac 完整模式与 iPhone / iPad 模式切换；移动模式下保持模块网络唤醒，不依赖手机 App |
| eSIM / 卡片 | 读取 EID、固件、空间与 Profile；下载、启用、改名、删除 Profile；卡片资料备注 |
| GPS / GNSS | 默认关闭，按需开启；本机读取并展示定位与菜单栏状态 |
| 模块工具 | 首次启用通话支持（先备份、可回滚）、语音运行时确认下载、AT 调试、网络诊断 |
| 通知与菜单栏 | 原生来电悬浮窗、短信通知、来电铃声、4G/GPS 菜单栏状态 |

## 本地持久化与多 SIM

### 存储位置

- 数据库：`~/Library/Application Support/DJOneHub/djonehub.db`（SQLite，WAL 模式，目录权限 `0700`，数据库文件 `0600`）
- 由 Go 后台作为唯一写入者；macOS App 通过 `127.0.0.1:7575` 本机 HTTP API 读写，不同步到任何云端。
- 保存内容：短信、发送记录与状态、通话记录、录音元数据、本地通讯录、SIM 身份记录、SIM 会话、SIM/模块电话本快照、设置。

### SIM 如何区分

- **ICCID 是逻辑 SIM 的主键**（去除空白、统一大写，保留前导零）。eSIM 切换 Profile 后 ICCID 改变，会自动识别为另一张逻辑 SIM。
- IMSI 仅作辅助校验，EID 记录 eUICC 芯片归属；本机号码（`AT+CNUM`）只用于显示，按 ICCID 缓存，不作为标识。
- 状态机跟踪当前活动 SIM：启动时读取 `AT+QCCID` / `AT+CIMI`；换卡或切换 eSIM Profile 前会先读取并保存旧 SIM 的模块短信；切换期间产生的事件先挂到观察会话，待 SIM 确认后再回填归属。
- 模块 ME 内存里遗留的旧短信不会被错误归到新 SIM；无法确认归属的记录显示为「未知 SIM」，不会被丢弃。
- 短信会话默认按 **「SIM + 对端号码」** 分开；回复旧 SIM 会话且当前活动线路不同会有提示。

### 短信写入规则

- 接收短信按指纹去重；读取本地删除后保留墓碑，防止模块残留短信被重新导入。
- 长短信分段先持久化再重组，跨后台重启不会丢失。
- 自动清理模块存储只在消息成功写入本地数据库之后执行；存在尚未拼完的长短信时会延后清理。
- 发送短信使用幂等键：后台先记录 `pending`，再执行 AT 发送，最终记录 `submitted` / `failed`；后台重启时遗留的 `pending` 标记为 `interrupted`，不会自动重发。
- 「清空本地短信」和「清空模块短信存储」是分开的操作，互相不影响。

### 通讯录与 SIM 电话本

- DJOneHub 维护独立本地通讯录，macOS 系统通讯录只是导入源：授权后生成快照并差分同步，系统联系人被删除时只撤销系统来源；未授权或权限被回收时仍可显示已导入的本地联系人。
- 本地支持新建、编辑、删除联系人和来源标记（系统 / SIM / 本地）。
- 「导入 SIM / 模块电话本」读取当前 SIM 的 `SM` 存储和模块 `ME` 存储，并自动跳过 eSIM Profile 备注编码条目（`VH1|...`），不会把它们当联系人。
- 「复制到 SM / ME」只在空闲索引写入姓名与号码，不覆盖已有条目（包括 eSIM 备注）；容量不足或字段不支持会明确提示。

### 通话提示音

在 App 的 **设置 → 通话提示** 中可分别开关（默认开启）：

- **等待音**：拨号后立即循环播放回铃音（450Hz 响 1 秒、静音 4 秒），接通、挂断或拨号失败时停止。
- **接通提示音**：通话进入已接通状态时播放一次上行双音。
- **结束提示音**：已接通的通话结束时播放一次下行双音；未接、拒接、取消拨号不播放。

提示音由 App 在本机实时合成 WAV，不依赖额外音频资源。

## 架构

```text
模块 / SIM
   │ USB / AT
   ▼
Go 后台（cmd/djonehub-macos）
   ├─ USB / AT、通话控制、语音路由管理
   ├─ 短信轮询与发送、SIM 识别状态机
   ├─ 本机 HTTP API（127.0.0.1:7575）
   └─ 唯一写入者 → internal/localstore → djonehub.db（SQLite）
                              ▲
                              │ loopback HTTP API
                    macOS App（DJOneHubNotifier，SwiftUI）
                              ├─ 电话 / 最近通话 / 录音 / 提示音
                              ├─ 短信会话 / 本地通讯录 / SIM 与电话本
                              ├─ eSIM、网络、GPS、AT 调试与设置
                              └─ 读取 macOS Contacts 作为导入源
```

- `cmd/djonehub-macos`：Go 后台、USB AT、短信/通话/网络/GPS/eSIM 与 HTTP API。
- `internal/localstore`：SQLite 持久化层（纯 Go 驱动 `modernc.org/sqlite`，无 CGO，支持本机 Universal 构建）。
- `macos/DJOneHubNotifier`：独立 SwiftUI App，所有界面与通知运行在主应用中。
- 本机 HTTP 服务只监听 `127.0.0.1:7575`，Web 控制台保留为兼容与诊断入口。
- 详细设计见 [docs/architecture.md](docs/architecture.md)、[docs/decision.md](docs/decision.md) 与 [docs/local-data-persistence-design.md](docs/local-data-persistence-design.md)。

## 安装

### 从已发布安装包

最近已发布的正式包：[Release v1.2.10](https://github.com/rogerbush007-a11y/DJOneHub-mac-enhanced/releases/tag/v1.2.10)。

- macOS 13+：`DJOneHub-macOS-universal-v1.2.10.dmg`
  - 打开 DMG，运行「安装 DJOneHub.command」。
  - 日常直接打开 DJOneHub App，或在终端执行 `djonehub start`。
- Windows x86-64：`DJOneHub-Windows-amd64-v1.2.9.zip`（实验版，尚未在真实 Windows + 模块上验证；不包含 macOS 专属的 USB Audio、通话提示音、原生通讯录导入等能力）。

### 从当前源码构建与安装

需要 macOS 13+、Go 1.26+、Xcode/Command Line Tools；Universal 构建需要完整 Xcode 生成 Intel 切片。

```sh
# 运行全部 Go 测试
go test ./...

# 构建通知 App 并自检
(cd macos/DJOneHubNotifier && ./build-app.sh)

# 构建本机 arm64 安装包（含后端、通知 App 与安装脚本）
./scripts/build-dmg.sh v1.2.10

# 安装到当前用户目录（会重启 LaunchAgent，不删除 djonehub.db）
(cd dist/dmg-stage && ./安装\ DJOneHub.command)
```

- 构建 Universal DMG：`./scripts/build-dmg-universal.sh v1.2.10`。
- 仅构建 Go 后端到 `dist/`：`./scripts/build-macos.sh`。
- 本地服务只监听 `127.0.0.1:7575`。首次通话时 App 会请求麦克风权限；首次同步系统通讯录时会请求通讯录权限。

### 卸载

优先使用安装包内的「卸载 DJOneHub.command」。它会停止 LaunchAgent 并删除 `~/Library/Application Support/DJOneHub`（**包括本地数据库、录音和铃声**）与 `~/Library/Logs/DJOneHub`（日志）。

如需保留数据，请先备份 `djonehub.db` 与 `recordings/` 目录。单纯重新安装/升级只会替换 `runtime` 与 `notifier`，不会删除 `djonehub.db`。

## 使用说明

### 首次使用

1. 插入模块并完成「设置 → 通话支持」向导：先备份原始 USB 配置，再补齐音频接口并回读验证；失败可回滚。
2. 首次使用双向通话前，在「设置 → 语音运行时」确认下载固定的上游运行时并校验 SHA-256；之后复用本机缓存。
3. 授予通讯录权限后，App 会把 macOS 系统通讯录导入本地；之后可在「通讯录」页刷新同步或手动管理。
4. 在「设置 → 连接模式」切换 Mac / iPhone / iPad 模式；切换到移动设备时无需手机安装 App。

### 短信

- 支持接收、发送、自动轮询、验证码预览和模块旧短信清理。
- 消息列表按 SIM 和对端号码分组；顶部可筛选 SIM、查看未读数和加载更早历史。
- 发送国际短信时请填写完整国际号码（例如 `+86138XXXXXXXX`）。
- 清理菜单分为「清空本地短信」与「清空模块短信存储」；两个操作互不影响。
- 发布截图或日志前必须隐藏手机号、短信正文和验证码。

### 通讯录与电话本

- 在「通讯录」页刷新系统通讯录；未授权时仍显示本地已导入联系人。
- 手动新建/编辑联系人只写入 DJOneHub 本地库，不会修改 macOS 系统通讯录。
- 「导入 SIM / 模块电话本」会跳过 eSIM 备注条目；「复制到 SM / ME」只写空闲索引。
- 同一联系人可能显示「系统」「SIM」「本地」来源徽标。

### 设置与通话提示

- 「设置 → 通话提示」控制等待音、接通提示音、结束提示音。
- 「设置 → SIM」列出已记录的 SIM 与当前活动 SIM，可给 SIM 设置别名。
- 「设置 → 通用」包含外观、语言、来电铃声；自定义铃声支持 `aiff` / `wav` / `mp3` / `m4a`，放入铃声文件夹后自动出现。
- 录音文件保存在 `~/Library/Application Support/DJOneHub/recordings`，通话记录中可展开查看。

### 网络、GPS、eSIM 与 AT

- 网络默认 Wi-Fi 优先、4G 兜底；可在网络策略中关闭 4G 上网。切换 USB 模式会触发模块重新枚举，短暂离线属于正常现象。
- GPS 默认关闭，开启后只在本机读取和展示。
- eSIM 管理针对插入模块的兼容 eUICC/eSIM 卡片，不是 Mac 内置 eSIM。下载、启用、改名、删除 Profile 都会写入实体卡片，操作中不要拔模块或切换 USB 模式；删除通常不可撤销。
- AT 指令可能改变网络注册、PDP、短信存储和 SIM 状态；不了解作用的写入命令不要执行。

## 常用命令

```text
djonehub start            启动后台并打开管理页面
djonehub start --demo     启动无硬件演示模式
djonehub stop             停止后台
djonehub status           查看运行状态
djonehub logs             查看实时日志（Control+C 退出）
djonehub open             打开管理页面
```

## 数据目录、隐私与备份

| 路径 | 内容 |
| --- | --- |
| `~/Library/Application Support/DJOneHub/djonehub.db`（及 `-wal` / `-shm`） | SQLite 本地数据库 |
| `~/Library/Application Support/DJOneHub/recordings/` | 通话录音 WAV |
| `~/Library/Application Support/DJOneHub/ringtones/` | 自定义来电铃声 |
| `~/Library/Application Support/DJOneHub/tones/` | 自动生成的提示音 WAV |
| `~/Library/Application Support/DJOneHub/module-backups/` | 首次启用/USB 配置调整前的模块备份 |
| `~/Library/Application Support/DJOneHub/voice-runtime/` | 经 SHA-256 校验的语音运行时缓存（不随仓库分发） |
| `~/Library/Logs/DJOneHub/` | `launchd.log`、`notifier.log`、`djonehub.log` 等日志 |

- SIM、短信、联系人、录音、卡片资料与 ICCID/IMSI/EID 标识只保存在本机，不上传云端。界面和日志中的敏感编号请脱敏后再分享。
- 备份数据库时请先停止后台，再完整复制 `djonehub.db` 连同 `-wal`、`-shm`；或在后台停止后使用 `sqlite3 djonehub.db ".backup backup.db"` 生成一致性快照。录音与自定义铃声单独备份。
- 日志可能包含号码、短信摘要、ICCID、EID、网络地址或模块状态，提交 Issue 前必须脱敏。

## 故障排查

- **没有声音 / 提示音**：确认「设置 → 通话提示」三项开关；查看日志中的 `DJOneHub tone` 与 `DJOneHub audio` 行，确认当前运行的是最新安装版本。
- **重新插拔模块后**：新后台会自动重连 USB AT 并继续处理短信/通话；若长时间未恢复，检查日志和 USB 枚举。
- **通话音频**：首次通话前授予麦克风权限；出现单向无声时检查设置页的模块语音路由与 USB 配置。
- **修改 USB 模式/首次初始化**：会先保存原始配置，验证失败自动恢复；过程中短暂离线可能持续十几秒。

## 目录结构

```text
cmd/djonehub-macos/       Go 后台、HTTP API、USB AT、通话/短信/网络/eSIM
internal/localstore/      SQLite 持久化层（SIM、短信、通话、录音、通讯录、电话本）
internal/backend/         AT / MBIM / QMI 统一能力接口
internal/modem/           模块发现、AT 指令与状态解析
internal/esim/            eUICC / Profile 管理
internal/config/          配置与设备记录
macos/DJOneHubNotifier/   独立 macOS SwiftUI App 与音频桥接
scripts/                  构建、打包与 DMG 脚本
packaging/                安装包内 README、启动器与安装脚本
docs/                     架构、决策、持久化设计与历史文档
```

## 开源范围与许可

- 本仓库采用 [PolyForm Noncommercial License 1.0.0](LICENSE)，第三方组件与署名见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
- 仓库和打包产物**不包含**模块侧语音运行时（`qdc507_aprv3.ko`、`qdc507_voice.ko`、`mavo-pcm-bridge.armv7`）。macOS App 仅在用户明确确认后从固定上游来源获取、逐个校验 SHA-256 并缓存到本机，不保证上游长期可用。
- 公开展示与分发边界见 [OPEN_SOURCE_SCOPE.md](OPEN_SOURCE_SCOPE.md)；话音媒体路径约定见 [docs/mavo-audio-parity-contract.md](docs/mavo-audio-parity-contract.md)。
- 本项目为非官方项目，与 DJI / Quectel 无关联；使用前请自行确认当地法规与运营商条款。详细历史文档保存在 [docs/](docs/)。
