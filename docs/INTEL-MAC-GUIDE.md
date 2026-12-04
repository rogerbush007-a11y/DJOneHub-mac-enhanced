# Intel Mac 安装与故障排查指南

在 Intel MacBook Pro 上，把大疆第一代 4G 模块用于蜂窝上网、短信收发和双向语音通话。

本分支基于 [rogerbush007-a11y/DJOneHub-mac-enhanced](https://github.com/rogerbush007-a11y/DJOneHub-mac-enhanced) 的 `v1.2.9`，基线提交为 `1c9c5da25ee79ebcc559b8d0c8128f541e932ca2`。2026 年 12 月 4 日在一台 Intel MacBook Pro 上完成真实 SIM 和另一部手机配合的验证。原作者提供的 Universal 包已包含 Intel 架构，本分支修正实机使用中发现的启动、日期解析和音频恢复问题。

本指南的硬件验证和 `-tested` 安装包对应 v1.2.9 修复版。上游后续新增的 iPhone/iPad 网络唤醒功能未参与当天的硬件回归。下方 fork 下载链接用于复现实测环境；基于上游最新主分支的构建需另行验证。

## 已验证的环境与功能

| 项目 | 实测情况 |
| --- | --- |
| 电脑 | Intel MacBook Pro（x86_64） |
| 系统 | macOS 15.7.4，x86_64 |
| 模块 | 大疆第一代 Baiwang QDC507，QDC507GLEFM21 |
| USB 身份 | `2CA3:4006`，保留原厂 VID/PID |
| 蜂窝数据 | 用户确认 4G 上网正常 |
| 短信 | 接收正常，发送测试短信并由接收方确认实际送达 |
| 电话 | 来电弹窗、接听、呼出、双向声音 |
| 连续通话 | 同一个 App 进程内连续两通呼出，再一通呼入，用户确认三通均有双向声音 |

这份记录对应一台电脑、一块模块和当天的 SIM/网络环境。其他 Intel 型号、macOS 版本、模块固件和运营商组合需要实机验证。长期运行、休眠唤醒、重插及长期反复通话尚未完成系统性验收。详见 [实测记录](INTEL-MAC-VALIDATION.md)。

## 安装

从 [本 fork 的发行页](https://github.com/Leon-Zhaohw/DJOneHub-mac-enhanced/releases/tag/v1.2.9-intel.20261204) 下载文件名含 `macOS-x86_64` 的完整 ZIP，及对应的 `.sha256` 校验文件。

- 优先选择带 `-tested` 后缀的 ZIP：核心 App、后台和 libusb 与当天通过真实通话测试的安装逐字节一致。
- 不带 `-tested` 后缀的 ZIP 为同一业务源码的重新构建包，已通过自检、架构及签名结构检查，未另做一轮硬件听音测试。

源码和使用说明位于 [Intel 修复分支](https://github.com/Leon-Zhaohw/DJOneHub-mac-enhanced/tree/intel-macos-compat-20261204)。

1. 更新已有安装时先在 App 中“完全退出”。解压完整 ZIP，保留 `DJOneHubNotifier.app`、`djonehub`、`scripts` 和安装命令之间的目录关系。
2. 插入已开通流量、短信和语音服务的 nano-SIM，使用支持数据传输的 USB 线连接模块。
3. 双击 `安装 DJOneHub.command`。它安装本机后台与原生 App，并注册登录后自动启动。
4. 打开 DJOneHub，确认 SIM 已接入、运营商已注册。首次安装的模块如尚未生成 USB 网卡，可在设置的 AT 调试中查询 `AT+QCFG="usbnet"`。该实测模块使用 `usbnet=1` 的 ECM 模式，上网模式设置和模块重启见下文。
5. macOS 阻止打开时，先尝试运行，再前往“系统设置 → 隐私与安全性”选择“仍要打开”。本地构建使用 ad-hoc 签名，尚未经过 Apple 公证。

安装位置为：

```text
~/Library/Application Support/DJOneHub/notifier/DJOneHubNotifier.app
```

日常打开该 App。关闭主窗口后可在菜单栏继续使用。“完全退出”会停止后台服务，之后需要重新打开 App 才能接收来电提示。

### 初次配置 4G 上网

确认使用本 README 对应的一代 QDC507。设置页的 AT 调试可发送以下查询：

```text
AT+QCFG="usbnet"
```

若仍为原厂模式 0，可在 AT 调试逐条执行以下配置和重启命令，等待模块重新枚举：

```text
AT+QCFG="usbnet",1
AT+CFUN=1,1
```

SIM 应已开通数据服务，APN 应适合当前运营商。随后在系统网络设置检查 Baiwang 网卡和 DHCP 地址。模块重启会短暂中断其蜂窝连接。实测中使用 Wi-Fi 保持电脑联网，单独验证模块蜂窝出口。项目的“检查 4G 出口”检查默认路由，其结果还需结合真实网页访问确认。

### 短信

在短信页撰写新信息，填入完整国际格式号码，例如中国大陆手机使用 `+86` 加 11 位手机号，中间不加空格。点击发送后，等待结果。

本分支把 App 短信请求超时从 8 秒提高到 65 秒，覆盖后台单段短信最长 45 秒的等待。多段长短信的耗时仍可能超过该窗口，需核对收件方后再重试，避免重复发送。

模块返回 `sent=true` 只代表提交成功，实际送达应由接收方确认。本次测试已完成接收方确认。后台默认关闭“读取后自动清理模块短信”，可在短信页自行开启。

### 首次启用双向语音

接通电话和传输声音是两条不同链路。设置显示“语音运行时已就绪”表示本机已下载组件，还需要模块侧 ADB、USB Audio、语音驱动和 Mac 麦克风/扬声器共同工作。

1. 在设置的“语音运行时”确认下载。App 从固定 MaVo 提交下载并校验组件。
2. 若模块已经具备 ADB/UAC，先直接进行通话测试。原厂组合末尾两位为 `0,0` 时，阅读下面的授权说明，再在发行包目录执行：

```sh
python3 scripts/enable-qdc507-voice.py --authorize-adb
```

辅助脚本面向本次验证的 QDC507 原厂 USB 身份。脚本检查当前无通话，先把 USB/网络/IMS/VoLTE 配置备份到本机，再使用旧式 `QADBKEY` 挑战完成授权，保留 `2CA3:4006` 和已有数据接口，只开启 ADB 与 USB Audio。授权密码仅在本机内存中生成和使用。

**这一步会持久授权模块 ADB 调试。配置备份能用于恢复 USB 设置，无法保证撤销 ADB 授权。模块重启期间网络会中断。请在理解这项变更后执行。**

3. 等待模块重新连接，确认设置中的 USB 配置末尾两个功能位均为 `1`。首次可能需要十几至几十秒。
4. 允许 App 使用麦克风。系统默认输入/输出选择 MacBook Pro 麦克风和扬声器，避免把模块自身的 AC/AS 设备当作电脑默认音频。
5. 首次通话会经 ADB 将已校验的运行时部署到模块临时目录，并建立语音路由。接通后等待数秒，再让双方讲话。
6. 连续测试两通呼出和一通呼入，分别确认双方有声音。

脚本会对不匹配的 USB 配置停止操作，请保留提示并检查实际模块身份。IMS/VoLTE、SIM 套餐与运营商兼容性仍是语音的前提。本次实测初始化前 `IMS=1,1`、`volte/disable=0` 已满足，辅助脚本保留这些值。模块内核需匹配上游语音运行时所要求的 `3.18.44`。

## 本分支的改动

- USB 启动探测使用现有的 12 秒超时保护，避免主服务卡在启动前。
- QDC507 AT 探测限定在 interface 2/3，避开诊断和数据接口。
- libusb 传输超时至少为 1 ms，避免不足 1 ms 被截断成无限等待。
- 接收完整秒与带小数秒的 ISO 8601 时间，修复来电记录解析失败引发的 App 重启后台循环。
- 延长短信提交请求超时，默认保留模块短信。
- 连接 Mac 音频桥的运行错误回调，清除失败会话标记以允许自动重连，并记录启动/失败信息。
- 提供经过本机实际执行的 QDC507 ADB/USB Audio 初始化辅助脚本、Intel 构建入口和使用说明。

文件级变更和技术边界见 [变更说明](INTEL-MAC-CHANGES.md)。[原版 README](UPSTREAM-README-v1.2.9.md) 保留供参考。

## 故障排查

| 现象 | 检查顺序 |
| --- | --- |
| 无法连接服务器 | 检查本机 `127.0.0.1:7575/api/health` 与后台日志，重新打开 App。该服务由本机后台提供 |
| 来电有回铃，Mac 无提示 | 保持 App 运行，查看 `call started ... incoming` 和后续是否出现后台重启。时间解析修复覆盖了本次遇到的问题 |
| 能收短信，发不出去 | 收件号码使用完整国际格式，记录实际错误，核对短信中心/套餐/运营商与收件方 |
| 通话接通无声 | 检查 ADB 和 AC/AS 接口是否存在、麦克风权限、默认音频设备、`notifier.log` 的 `audio` 错误与模块语音路由状态 |
| 挂断后语音状态变为未启动 | 语音路由按通话生命周期启停，下一通接通后应重新启动。单凭空闲时 `ready=false` 无法判断授权丢失 |
| 换卡后表现不同 | 重新核对 SIM 服务、IMS/VoLTE 和运营商配置 |

日志目录为 `~/Library/Logs/DJOneHub/`。本机配置与模块备份目录为 `~/Library/Application Support/DJOneHub/`。日志和备份可能包含号码、短信与 SIM 标识，分享前先脱敏。

## 从源码构建 Intel 安装包

需要 Intel Mac、完整 Xcode（本次使用 Swift 6.2.3）、Go 1.26.3 或更新的兼容版本、系统 `make`、`curl`、Python 3，以及可以下载 Go 依赖和 libusb 源码的网络。

```sh
./scripts/build-intel.sh
```

输出位于 `dist/`，包括带完整目录结构的 ZIP 和 SHA-256。2026-12-04 已在实测机上从保存后的源码完整运行该脚本，通过编译、App 自检、签名与动态库路径检查。构建脚本仅生成 `x86_64` 包。在本次实测机上，签名采用 ad-hoc；首次打开可能需要系统确认。

## 来源与许可证

本分支继续遵循上游的 PolyForm Noncommercial 1.0.0，仅允许许可证定义的非商业用途。保留原始版权、Required Notice 和各第三方许可证。MaVo 主机端代码、libusb 等组件分别遵循其自己的许可。

模块侧语音运行时从固定上游获取，本仓库及发行包不包含 `.ko` 和 `.armv7` 文件。初始化辅助脚本参考了 [DJOneHubNative 的 QDC507 研究](https://github.com/cr-zhichen/DJOneHubNative/blob/v1.1.2/docs/MODULE_RESEARCH.md)，使用系统 OpenSSL 完成旧式授权计算。该参考项目提及的 QADBKEY 兼容资料来源保留在第三方说明中。

Required Notice: Copyright iniwex5 (https://github.com/iniwex5/vohive)
