# FCM Keeper · FCM 监控

让**国行三星手机在不开代理的情况下也能及时收到 Google 推送（FCM）**，并用一个 App 实时看到推送是否正常。

需要 root。已在 Galaxy Z Fold8 Ultra（SM-F9760，国行 CHC 固件，Android 17，KernelSU）上验证。

<p>
<img src="docs/images/home.png" width="270" alt="主页：状态、今日数字、推送延迟图">
<img src="docs/images/charts.png" width="270" alt="连接时间带与最近推送">
<img src="docs/images/about.png" width="270" alt="关于">
</p>

---

## 为什么需要它

在国内用国行三星手机，即使装好了 Google Play 服务，推送也常常收不到或要等很久。原因有两层：

1. **三星国行系统会主动切断 Google Play 服务的联网。** system_server 里有一个 `GmsAlarmManager` 组件，同时满足以下条件时，它会用系统防火墙禁止 Google Play 服务、Google 配置更新、Google 日历同步联网，并限制它们的后台任务：
   - 系统区域是中国（`ro.csc.country_code=CHINA`）；
   - 默认通话卡是中国的 SIM 卡（ICCID 以 8986/8985 开头）；
   - 访问不了 `https://www.google.com/`；
   - **没在充电**。

   所以常见的现象是：开着代理、或者插着充电器时推送正常；拔掉充电器、关掉代理后，推送就断了。设备维护里看似相关的开关在这个机制上不起作用。

2. **推送长连接容易「假在线」。** 在移动网络下，Google Play 服务大约 14 分钟才发一次心跳。连接如果被中间网络悄悄断掉，最坏要十几分钟才会发现，这期间的推送都积压在服务器上。

另外，`mtalk.google.com`（FCM 的长连接服务器）目前在国内多数网络下**可以直连**，不需要代理。实测在联通宽带和联通移动网络下都能连上，只是偶尔会被中断。

完整的分析过程和证据见 [docs/how-it-works.md](docs/how-it-works.md)。

## 它做了什么

一个 root 守护程序每 3 分钟检查一次（熄屏时也会按时唤醒）：

| 问题 | 处理 |
|---|---|
| 三星把 Google Play 服务的联网切断了 | 以系统身份调用三星用的同一个接口，把相关应用的联网**重新放开**。不伪造充电状态，不影响其他应用 |
| 三星的防火墙规则被重建 | 在防火墙链最前面放行 DNS（53）和 FCM 端口（5228~5230），作为兜底 |
| 长连接假在线 | 让 Google Play 服务立刻发一次心跳，15 秒内没回应就判定为假在线，**强制断开并重连** |
| 某个推送服务器地址一直连不上 | 自动探测可直连的服务器地址，挑最快的写入 hosts（运行时挂载，重启即还原） |

「FCM 监控」App 负责：

- 显示推送是否正常（绿 / 黄 / 红），通知栏常驻状态；
- 推送延迟 24 小时散点图、连接与三星拦截的 24 小时时间带、今日推送数和断线次数、最近推送列表；
- 启动、停止守护程序，立即检查，查看日志；
- **守护程序内置在 App 里**：拿到 root 后自动释放并启动，App 升级时守护程序随之升级。

App 被杀后台**不影响**保活，守护程序是独立的 root 进程。

## 安装与使用

1. 从 [Releases](../../releases) 下载 `FCM-Monitor-v*.apk` 并安装。
2. 打开「FCM 监控」，在 root 管理器（KernelSU / Magisk）里允许它使用 root。
3. 稍等片刻，App 会自动把守护程序释放到 `/data/adb/fcm-keeper` 并启动，顶部状态变成绿色的「FCM 正常」。
4. 允许 App 发送通知，状态会常驻在通知栏。

之后正常使用手机即可。建议：

- **把需要推送的 App 移出三星的「深度休眠应用」**（设置 → 电池 → 后台使用限制），否则推送送到手机后会因为 App 处于「已停止」状态而被系统丢弃（App 里会标红显示「被丢弃」）；
- 不要在设置里对需要推送的 App 点「强制停止」，原因同上。

### 主页说明

| 区域 | 含义 |
|---|---|
| 状态卡 | 绿 ✓ 正常；黄 ! 有推送延迟超过 60 秒，或三星拦截还没解除；红 ✕ 推送没连上，或守护程序没运行 |
| 今日推送 / 今日断线 / 自动放开拦截 | 今天 0 点以来的计数 |
| 推送延迟 · 24 小时 | 每个点是一条推送。纵轴是从服务器发出到手机收到的延迟。红点表示超过 60 秒或被丢弃。点按或左右拖动查看是哪个 App |
| 连接 · 24 小时 | 上条：推送连接是否在线；下条：三星是否在拦截（黄色表示在拦截，但已被放开）。灰色表示没有数据，例如守护程序没运行或手机关机 |
| 最近推送 | 最近 5 条经 FCM 送达的推送 |
| 详情 / 日志 / 设置 / 关于 | 连接和守护程序的技术细节、事件日志、自动启动开关、项目信息 |

延迟是这样算的：FCM 消息 ID 里带有服务器发出时的时间戳（微秒），用手机收到的时间减去它。

## 注意事项

- **需要 root。** 只在 KernelSU 上验证过；Magisk 理论上可用（同样支持 `su -M`），但没有测试。
- **临时 root：** 如果你的 root 重启后会消失，守护程序也会随之停止。重新取得 root 后打开一次 App（或亮屏等一分钟，后台服务会自动探测 root），守护程序会被自动拉起。
- **只对三星国行有意义。** 非三星、或非国行固件没有这套拦截。不过守护程序的心跳和重连功能对所有机型都有效，App 的监控也照常可用。
- **只在一台机型上验证过。** 拦截放开用的是系统接口 `INetworkManagementService` 的事务码 91 / 92。三星系统更新后事务码可能变化，届时「自动放开拦截」会失败，日志里会写明，监控页会显示「三星拦截中」。
- **端口放行的副作用：** 被三星「联网控制」禁止的其他 App 也能做域名解析了，但它们的实际连接仍然会被拒绝。
- **推送列表只包含经 FCM 送达的推送。** 微信等 App 在进程存活时用自己的长连接收消息，这部分不经过 FCM，不会出现在列表里，属于正常现象。
- **「被丢弃」** 表示推送已经到了手机，但对应 App 处于「已停止」状态，系统不允许唤醒它，这条推送就永久丢失了。解决办法：打开一次那个 App，并把它移出深度休眠。
- **耗电：** 守护程序每 3 分钟唤醒一次，每次只做几条系统查询和一个心跳。实际耗电没有系统地测过，欢迎反馈。
- **不修改系统分区。** 所有改动（防火墙规则、hosts 挂载、联网放行）都在运行时生效，重启即还原。
- 本项目与 Google、三星无关。请仅在自己的设备上使用，风险自担。

## 命令行

守护程序装在 `/data/adb/fcm-keeper/`：

| 命令（root） | 作用 |
|---|---|
| `su -M -c sh /data/adb/fcm-keeper/start.sh` | 启动（已在运行则跳过） |
| `su -c sh /data/adb/fcm-keeper/stop.sh` | 停止 |
| `su -c /data/adb/fcm-keeper/fcm-keeper-run snapshot` | 输出当前全部状态（JSON，App 用的就是它） |
| `su -c /data/adb/fcm-keeper/fcm-keeper-run samsung [fix]` | 查看三星拦截状态，加 `fix` 立即放开 |
| `su -c /data/adb/fcm-keeper/fcm-keeper-run probe` | 探测可直连的 FCM 服务器地址 |
| `su -c /data/adb/fcm-keeper/fcm-keeper-run fw-clear` | 删除防火墙放行规则 |
| `su -c /data/adb/fcm-keeper/fcm-keeper-run hosts-clear` | 清除写入 hosts 的地址 |
| `su -c touch /data/adb/fcm-keeper/disable` | 暂停检查（删除该文件恢复） |

| 文件 | 内容 |
|---|---|
| `events.log` | 事件日志（启动、放开拦截、假在线、重连、换地址） |
| `status.json` | 守护程序当前状态和累计计数 |
| `history.jsonl` | 图表用的历史记录，保留 48 小时 |

## 卸载

```sh
su -c sh /data/adb/fcm-keeper/stop.sh
su -c /data/adb/fcm-keeper/fcm-keeper-run fw-clear
su -c 'grep -q " /adb/fcm-keeper/hosts /system/etc/hosts " /proc/self/mountinfo && umount -l /system/etc/hosts'
su -c rm -rf /data/adb/fcm-keeper
```

然后卸载「FCM 监控」App。三星那边被放开的联网状态会在下次三星重新判定时恢复，或重启后恢复。

## 从源码构建

需要 Go 1.26+（依赖 `golang.org/x/sys v0.49.0` 的要求）、JDK 17、Android SDK（API 34）。

```sh
echo "sdk.dir=/path/to/android-sdk" > app/local.properties
./build.sh        # 测试并编译守护程序 → 放进 App → 构建 APK，产物在 dist/
```

签名：在 `app/keystore.properties` 里填 `storeFile`、`storePassword`、`keyAlias`、`keyPassword`（该文件不入库）；不提供时使用 debug 签名。

## 项目结构

```
daemon/     守护程序（Go，交叉编译为 arm64 静态二进制）
  main.go       主循环：每 3 分钟检查、心跳、假在线判定、重连
  samsung.go    识别并放开三星的 Google Play 服务联网拦截
  firewall.go   防火墙兜底放行规则
  hosts.go      探测可直连的服务器地址、写 hosts
  history.go    24 小时历史记录
  snapshot.go   给 App 的状态快照
  wake_linux.go 能唤醒 CPU 的定时器与 wakelock
scripts/    start.sh / stop.sh
app/        「FCM 监控」安卓 App（Kotlin，无第三方 UI 库）
docs/       原理说明与截图
```

## 开发者

项目开发：Sl11p &lt;renzhengfei@msn.com&gt;

同作者的另一个项目：[esim-local-manager](https://github.com/Laiqingde/esim-local-manager)，解除三星国行手机的 eSIM 区域和数量限制。

## 许可证

[MIT](LICENSE)
