# DJOneHub 本地数据持久化设计

状态：方案已实现（Go 本地存储 + macOS App 接入）。范围仅 macOS 端。
本文覆盖：短信、通话记录、录音索引、本地通讯录、SIM/模块电话本、多 SIM 区分。

## 1. 已确认的产品决策

| 项 | 决策 |
| --- | --- |
| 范围 | 短信 + 通话记录 + 录音索引一起做 |
| 通讯录 | DJOneHub 维护独立本地通讯录；macOS 本机系统通讯录作为导入源（第一版不写回系统通讯录） |
| SIM / 模块电话本 | 需要导入 / 导出 |
| 保留策略 | 默认不设上限，用户手动清理 |
| 平台 | 只做 macOS 端 |
| 短信会话 | 默认按「SIM + 对端号码」分开展示 |

## 2. 现状与约束

- 后台 Go 进程：短信 `a.sms`（内存、500 条上限）、通话 `a.callHistory`（内存、100 条上限）、长短信拼接器（内存）、`auto_cleanup_me` 设置（内存）。App 在系统唤醒/重新打开时通过 `launchctl kickstart -k` 重启后台，内存数据全部丢失。
- 发送短信后台不记录；App 用页面内 `@State sent` 暂存。
- 模块 ME 短信默认读取后自动删除；本地删除与模块清理目前是同一个动作。
- 通讯录由 Swift 通过 `Contacts.framework` 实时读取，无本地副本；号码归一化与匹配在 Swift 侧。
- SIM 身份：`AT+QCCID` 读 ICCID、`AT+CIMI` 读 IMSI、`AT+CNUM` 读本机号码；eSIM 切换返回 `target_iccid` 后重启模块使 Profile 生效。
- 现有本地持久化：`~/Library/Application Support/DJOneHub/` 下 JSON 原子写入（目录 `0700`、文件 `0600`）。
- 隐私边界：所有数据只保存在本机，服务仅监听 `127.0.0.1:7575`，不上云。
- 后台是短信/通话状态的唯一写入者，Swift App 通过本机 HTTP API 读取与操作。

## 3. 总体架构

```
模块 / SIM ──USB AT──> Go 后台（轮询、发送、清理、SIM 识别、电话本读写）
                           │ 唯一写入者
                           ▼
                 ~/Library/Application Support/DJOneHub/djonehub.db
                           ▲
                           │ 127.0.0.1 HTTP API（分页 / 增量 / 操作）
                     SwiftUI App
                           ▲
                           │ 授权读取 -> 快照导入
                   macOS Contacts.framework

录音文件、自定义铃声：仍保存在文件系统；库中存元数据及与通话的关联。
```

### 存储选型

- **SQLite，Go 侧持有，纯 Go 驱动（候选 `modernc.org/sqlite`）**：无 CGO，macOS Universal（arm64 + x86_64）构建简单；事务、索引、分页、唯一约束、后续全文搜索都可用。
- 数据库路径：`~/Library/Application Support/DJOneHub/djonehub.db`（沿用 `os.UserConfigDir()`）；目录 `0700`、文件 `0600`；WAL 模式、`busy_timeout`、外键开启。
- 写入收敛到后台单一写者；事务尽量短，**不在持有数据库事务时等待 AT 指令**。
- schema 版本用 `PRAGMA user_version`（或 `meta` 表）管理，内嵌迁移脚本，启动时自动升级。
- `demo` 模式使用内存库或独立 demo 库；测试使用临时目录，绝不触碰真实库。
- 现有 JSON 小文件（`profile-notes.json`、`network-policy.json` 等）暂不迁移，避免扩大改动面；`auto_cleanup_me` 等运行设置改为入库。
- 备份/导出：一致性备份用 SQLite 在线备份或 `VACUUM INTO` 生成到 `DJOneHub/backups/`；不直接复制运行中的 WAL 主文件。
- 加密：第一版依赖 FileVault + 文件权限；应用层加密不做。ICCID/IMSI/EID 在日志和界面中脱敏，数据库保存完整值。

## 4. SIM 身份与区分

### 4.1 标识层级

| 标识 | 定位 | 用途 |
| --- | --- | --- |
| **ICCID** | 逻辑 SIM 的唯一主键 | `sims.iccid UNIQUE`；去空格、统一大写、按字符串保存，保留前导零 |
| IMSI | 辅助校验 | 同一个 ICCID 下记录/更新；不作为主键，不用于跨 ICCID 合并 |
| EID | eUICC 芯片标识 | 记录归属；同一 EID 下不同 ICCID 是不同 Profile，即不同逻辑 SIM |
| 本机号码（CNUM） | 仅展示 | 可为空、延迟、切卡后可能残留旧值；按 ICCID 缓存，不可作为标识 |
| IMEI / 模块 | 设备 | 与 SIM 无关，不进入 SIM 键 |

数据来源：
- 实时身份：`AT+QCCID`（失败参考 `AT+CIMI`），复用 `usbATStatus()` 逻辑。
- eSIM 切换：`target_iccid` 只是期望值；最终以模块重启重连后 `AT+QCCID` 读回为准。
- 同一 ICCID 再次插入 → 复用同一 `sims` 记录；eSIM Profile 删除 / 换卡不删除 `sims` 记录，历史仍可显示来源。

### 4.2 表结构

```
sims
  id            INTEGER PK
  iccid         TEXT UNIQUE NOT NULL     -- 归一化
  imsi          TEXT
  eid           TEXT
  own_number    TEXT                     -- 按 ICCID 缓存
  display_name  TEXT                     -- eSIM Profile 名或用户别名
  operator      TEXT
  is_esim       INTEGER
  first_seen_at / last_seen_at

sim_sessions
  id            INTEGER PK
  sim_id        INTEGER NULL -> sims.id  -- 未确认前为空
  started_at    TIMESTAMP                -- 进入一次观测窗口
  ended_at      TIMESTAMP NULL
  confirmed_at  TIMESTAMP NULL
  end_reason    TEXT
```

`messages`、`calls`、`recordings` 通过 `sim_id` 关联；`sim_phonebook_entries`、`contact_sources` 也记录来源 SIM。

### 4.3 当前 SIM 状态机

状态：`unreadable`（无卡/PIN 锁/未就绪）、`unknown`、`stable(sim_id)`、`switching(from, expected_target)`。

- 启动/重连：先 `unknown`；连续稳定读到同一 ICCID（防瞬时抖动）后进入 `stable` 并创建新的 `sim_sessions` 记录。
- 状态轮询：ICCID 变化时经稳定确认后切换 `stable`，结束旧 session、开启新 session。
- SIM 不可读（`AT+CPIN?` 非 READY、`AT+QCCID` 失败）：进入 `unreadable/unknown`；短暂读失败不立即判定换卡。
- `switchESIM`：
  1. 切换前先完整轮询一次旧 SIM，落库其短信；
  2. 标记 `switching`（携带期望 `target_iccid`）；切换期间新产生的事件只关联当前观测 session，不直接归属某张 SIM；
  3. 模块重启重连、`AT+QCCID` 实际读回后确认；读回值必须等于期望值，否则记录告警并以实际值为准；
  4. session 确认后回填该 session 内 `sim_id IS NULL` 的短信/通话。
- 事件写入数据库时：已知 `stable` 则写 `sim_id`；`unknown/switching` 则写 `sim_id NULL` + `session_id`，由后续 session 确认回填；始终无法确认的保留为“未知 SIM”，不丢数据、不猜测。
- **ME 旧短信残留**：ME 是模块内存，不随 SIM 隔离。换卡前先完成旧卡轮询；新卡下读到的短信若时间戳早于当前 SIM session 生效时间，不归属新 SIM（无歧义时归属旧 session 的 SIM，否则未知）。

## 5. 数据模型

### 5.1 通讯录（DJOneHub 本地通讯录）

```
contacts
  id             TEXT PK (UUID)
  display_name   TEXT NOT NULL
  given_name / family_name / organization / note   TEXT
  photo_blob     BLOB          -- 缩略图，限制大小
  created_at / updated_at
  deleted_at     TIMESTAMP NULL

contact_phones
  id                   INTEGER PK
  contact_id           TEXT -> contacts.id
  raw_number           TEXT     -- 展示/拨号原样保留
  normalized_number    TEXT     -- 匹配用，建索引
  label                TEXT
  is_primary           INTEGER

contact_emails
  contact_id, email, label

contact_sources          -- 来源与同步关系，不直接决定联系人是否存在
  id              INTEGER PK
  contact_id      TEXT -> contacts.id
  source          TEXT    -- system / manual / sim
  external_key    TEXT    -- 系统 CNContact identifier 或 sim:<sim_id>:<storage>:<index>
  source_sim_id   INTEGER NULL
  storage         TEXT NULL -- SM / ME
  raw_name        TEXT NULL
  raw_number      TEXT NULL
  active          INTEGER -- 来源侧是否仍存在
  last_seen_at
  UNIQUE(source, external_key)

sim_phonebook_entries    -- 卡/模块电话本快照
  sim_id, storage (SM/ME), entry_index, name, number, raw_text, imported_at
  PRIMARY KEY(sim_id, storage, entry_index)
```

- 号码保留 `raw` + `normalized` 两份；归一化规则统一在 Go 侧，Swift 通过 API 共用；现有“去 +86 / 后 7 位后缀匹配”规则需复核，后缀匹配只用于姓名解析兜底，不用于会话合并。
- 系统通讯录同步：Swift 授权读取完整快照上传，后台按 `source='system'` 的 `external_key` 做差分 upsert；系统侧消失的标记 `active=0`，不物理删除联系人、不影响手动条目或 SIM 来源条目。
- 权限被拒或读取失败时，显示上次同步的本地联系人。
- SIM/模块电话本导入：后台经 AT 读取 `SM` / `ME`，跳过 eSIM 备注编码条目（`DJNote|` 前缀，`decodeModuleProfileNote` 对应格式）；写入 `sim_phonebook_entries`，并通过 `contact_sources(source='sim')` 关联或新建本地联系人（按归一化号码去重）。导出只做显式“复制到 SIM/ME”：先读容量与占用，绝不覆盖 eSIM 备注索引，字段仅姓名+号码且受长度限制，作为副本而非双向同步。

### 5.2 短信

```
messages
  id                  TEXT PK (UUID)
  sim_id              INTEGER NULL -> sims.id
  session_id          INTEGER NULL -> sim_sessions.id   -- 归属待确认时使用
  peer_raw            TEXT
  peer_normalized     TEXT NOT NULL
  direction           TEXT    -- incoming / outgoing
  body                TEXT NOT NULL
  occurred_at         TIMESTAMP  -- PDU 时间（UTC），缺失时用接收时间
  stored_at           TIMESTAMP
  code                TEXT NULL
  source              TEXT    -- module_import / module_push / local_send
  source_ref          TEXT NULL  -- 模块存储引用/PDU 标识
  dedupe_key          TEXT UNIQUE NULL  -- 接收短信去重指纹
  client_request_id   TEXT UNIQUE NULL  -- 发送幂等键
  status              TEXT    -- received / pending / submitted / failed / interrupted
  error               TEXT NULL
  segments            INTEGER NULL
  read_at             TIMESTAMP NULL
  created_at / updated_at

sms_pending_segments   -- 长短信未拼完的分段，跨重启保留
  key, total, seq, sender, body, occurred_at, updated_at

message_tombstones     -- 本地删除后防止从模块重新导入
  dedupe_key PRIMARY KEY, deleted_at, reason
```

- 会话键默认 = `(sim_id, peer_normalized)`；`sim_id IS NULL` 归入“未知 SIM”分组；JSON 无 SIM 回填后自动进入对应会话。
- 接收去重：由发送方、正文、时间戳、来源引用等生成稳定指纹，唯一约束兜底，覆盖 SM/ME 双份、重复轮询、重启重读。
- 发送幂等：App 每次点击发送生成 `client_request_id`；后台先插入 `pending` 再发 AT；成功更新 `submitted`，失败更新 `failed`；进程中断遗留的 `pending` 启动时标记 `interrupted`（状态未知），**不自动重发**。`submitted` 仅表示模块已接受（`+CMGS`），不表示运营商送达。
- 索引：`(sim_id, peer_normalized, occurred_at)`、`(occurred_at)`、`(dedupe_key)`、`(client_request_id)`。全文检索后续再评估。

### 5.3 通话与录音

```
calls
  id              TEXT PK
  sim_id          INTEGER NULL
  module_index    INTEGER
  direction       TEXT
  state           TEXT
  number_raw      TEXT
  started_at / updated_at / ended_at
  missed          INTEGER
  interrupted     INTEGER   -- 后台重启时仍处于活动态

recordings
  id              INTEGER PK
  call_id         TEXT NULL -> calls.id
  sim_id          INTEGER NULL
  file_name       TEXT UNIQUE  -- 相对 recordings 目录，禁止路径穿越
  started_at      TIMESTAMP
  duration_ms     INTEGER NULL
  size_bytes      INTEGER NULL
  created_at
```

- 通话状态变化时同步落库；后台启动时把残留活动通话置为中断，不丢记录。
- 现有录音文件仍留在 `DJOneHub/recordings`；启动时扫描目录与库对账，已有可按文件名关联的尽量关联；新录音写入元数据行。
- `DELETE` 本地通话/录音记录时，录音文件是否同时删除必须显式选择，默认只删库记录不删文件（或反之需在 UI 明确，实现时统一）。

### 5.4 元数据 / 设置

```
meta(key PRIMARY KEY, value)   -- schema_version、auto_cleanup_me 等
```

`auto_cleanup_me` 等当前重启即重置的设置一并持久化。

## 6. 核心写入流程

### 6.1 接收短信

1. USB AT 读取模块短信 PDU 并解析；长短信分段写入 `sms_pending_segments`（跨重启），拼齐后得到完整消息。
2. 计算 `dedupe_key`；已存在或命中 `message_tombstones` 则跳过。
3. 确定归属：`stable` SIM 直接写；否则写 `sim_id NULL` + 当前 `session_id`。
4. 单事务提交消息（及清理已拼合分段）。
5. **提交成功后**，若开启自动清理且没有未完成的长短信分段，再删除模块 ME 存储。
6. 更新变更游标，供 App 增量拉取与通知。
7. 崩溃/断电发生在步骤 4 之前：模块仍有短信，下次重读；发生在 4 之后：消息已持久化；发生在 5 之后：本地已有。清理失败只记录状态，不影响消息。

### 6.2 发送短信

1. App 调用发送接口，携带 `phone`、`message`、`client_request_id`。
2. 后台按幂等键查重；写入 `pending` 并记录发送时的活动 `sim_id`。
3. 执行 AT 发送（多段）；成功 → `submitted`，失败 → `failed`（含已发送段数/错误），返回保存后的消息记录。
4. App 不再维护 `SentSMS` 内存态，直接刷新/增量取库中记录。

### 6.3 清理语义（彼此独立）

| 操作 | 模块存储 | 本地库 | 说明 |
| --- | --- | --- | --- |
| 自动清理模块短信（开关） | 删除 ME | 不动 | 必须在本地落库成功后执行 |
| 清空模块短信 | 删除 SM/ME | 不动 | 用户明确操作 |
| 删除本地某条/清空本地历史 | 不动 | 删除并记录 tombstone | 防止模块残留短信重新导入；提示可同时清模块 |

## 7. 本地 HTTP API 草案

- SIM：`GET /api/sims`（列表 + 当前活动 SIM + 状态）、`PATCH /api/sims/{id}`（别名）。
- 短信：
  - `GET /api/messages/threads?sim_id=&cursor=` 会话列表（最后一条、时间、未读数）；
  - `GET /api/messages/thread?sim_id=&peer=&before=&limit=` 单会话分页；
  - `GET /api/messages/changes?after=` 增量（通知/轮询用，避免全量）；
  - `POST /api/messages/send`（含幂等键）；
  - `DELETE /api/messages`（本地删除/清空，参数明确范围）、`POST /api/messages/clear-module`。
- 通话/录音：`GET /api/calls/status`（历史改为分页/游标，活动通话保持）、`GET /api/calls/history?before=&limit=`、`DELETE /api/calls`、录音元数据查询。
- 通讯录：`GET /api/contacts?query=&page=`、`PUT/POST/DELETE /api/contacts`、`GET /api/contacts/resolve?number=`、`POST /api/contacts/system-sync`（Swift 上传快照）、`POST /api/contacts/sim/import`、`POST /api/contacts/sim/export`。
- 旧 `/api/sms` 等接口在过渡期保留为兼容封装或直接由新版 App 替换；不长期维护两套数据源。

## 8. 界面行为

- 短信会话列表默认按「SIM + 对端号码」分组；每条会话/消息显示 SIM 徽标（别名、或运营商 + ICCID 后四位）；支持按 SIM 筛选 / 查看全部；未知 SIM 单独分组。
- 回复旧 SIM 会话时，如果当前活动 SIM 不同，发送前明确提示“将从当前线路 X 发送”（或引导先切换 Profile）。
- 发送状态展示：发送中 / 已提交 / 失败 / 状态未知；失败可手动重试（生成新请求或复用需用户确认，不自动重发）。
- 通讯录：本地库为主；顶部“从本机通讯录刷新”触发导入同步；可手动新增/编辑；显示来源标记；权限被拒时仍显示本地已导入联系人。
- SIM/模块电话本：进入“SIM 电话本”页读取当前卡/模块条目、导入到本地、选择联系人复制到卡；显示容量、字段限制与将写入的索引预览。
- 通话记录、录音、未接提醒从持久化库读取；支持本地清理。
- 本地数据入口：显示数据库大小、各 SIM 记录数；提供导出（可选 vCard / JSON）与备份说明。

## 9. 测试与验收要点

- 后台重启、系统唤醒（`kickstart -k`）后短信、发送记录、通话、搜索分页、联系人、设置全部保留。
- 崩溃注入：读取后落库前、落库后清理前、发送中重启；无丢失、无重复、无自动重发。
- 长短信分段跨重启拼合，未拼完不清理模块短信。
- 重复轮询、SM/ME 双份、模块重复推送只入库一次。
- 换 SIM / eSIM Profile 切换：旧卡先轮询、切换期间事件归属延迟回填、ME 旧短信不被错误归到新卡、未知 SIM 不丢。
- 本地删除后模块残留短信不复活（tombstone）；模块清理与本地清理互不影响。
- 系统通讯录快照同步的增删改差集、权限拒绝回退、SIM 电话本过滤 eSIM 备注条目与不覆盖备注索引。
- 分页/增量接口在大历史量下的响应与内存占用。
- 文件权限（目录 0700、库 0600）、日志脱敏、demo/测试隔离。

## 10. 分期实施建议

1. **存储基础 + SIM 注册**：SQLite 封装、迁移、`sims/sim_sessions`、SIM 状态机与切换流程；单元测试。
2. **短信与通话持久化**：接收/发送写穿、长短信分段、去重/tombstone、清理语义拆分、通话与录音元数据；API 分页/增量；App 短信/通话页改造（按 SIM 分会话、发送状态）。
3. **通讯录本地化**：本地通讯录 CRUD、系统通讯录快照导入同步、权限回退、联系人选择与姓名解析改走后台；SIM/模块电话本导入导出。
4. **完善**：导出/备份、设置入库、旧数据/旧录音对账、文档与卸载说明更新、端到端验收。

## 11. 实现前需小验证的技术点

- 所选纯 Go SQLite 驱动在 macOS arm64/x86_64 构建下的体积、性能与所需 SQLite 特性（WAL、外键、后续 FTS）。
- 现有录音文件名与通话 ID 的关联规则，确定对账策略。
- eSIM 切换期间短信轮询时序（切换重启导致 USB 断开/重连）在真实模块上的观测时长与稳定窗口参数。
