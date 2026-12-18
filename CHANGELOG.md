# Changelog

格式参照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)。App 和守护程序各自有版本号：App 的 APK 里内置了对应版本的守护程序。

## [App 0.7.1 / 守护程序 0.7.5] — 2026-12-18

### App
- 「最近推送」卡片改为翻页设计：最多显示最近 50 条，每页 5 条，底部提供「上一页 / 第 x / y 页 / 下一页」；首页和末页时对应按钮置灰，页面数据未变化时不重建列表。
- versionCode 12 / versionName 0.7.1。

### 守护程序（`daemon/`）
- 退出免检测时记录日志「退出免检测（原因），恢复正常检查」，覆盖手动时段与夜间省电两种原因。
- version 0.7.5。

### 验证
- `go test -count=1 ./...`、Gradle `assembleRelease`（含 lintVital）通过。
- 真机（SM-S9210 / Android 16）：临时设置手动免检测窗口 16:00–16:20，日志依次记录「进入免检测时段（manual）」和「退出免检测（manual），恢复正常检查」；「最近推送」显示「最近 50 条」与「第 1 / 10 页」，翻页、边界置灰正常。

## [App 0.7.0 / 守护程序 0.7.4] — 2026-12-16

首页信息架构与刷新链路优化：底部按钮改为顶部三标签页，新增 FCM 应用统计，并补充加载态、失败保留旧数据等体验细节。

### App
- 顶部标题与「详情 / 日志 / 设置」三标签栏（样式参考 FCM 冻结匣）；原详情、日志、设置弹窗改为整页展示，关于并入设置页。
- 详情页新增「在用的 FCM 应用」卡片：按应用清单里的 `c2dm.intent.RECEIVE` / `firebase.MESSAGING_EVENT` 组件识别接入 FCM 的应用，支持「有推送记录 / 全部已接入」筛选并显示今日推送条数；最近推送列表由 5 条增加到 10 条。
- 状态卡新增「上次更新 HH:mm」与「刷新」入口；刷新失败时保留上次数字、图表与启动/停止状态，并标注「数据可能过时」，不再清空页面；加载中与读取失败状态分离。
- 设置改为页面内即时生效，连续操作合并写盘（400ms 防抖），页面销毁前补写尚未落盘的配置。
- 快照解析与应用信息查询移到 IO 线程；推送延迟图选中高亮跨刷新保留；读取失败后点按空图表不再出现 1970 年时间。
- versionCode 11 / versionName 0.7.0。

### 守护程序（`daemon/`）
- 新增 `snapshot light` 轻量快照：跳过 24 小时历史大数组、事件日志与 iptables 计数，仅保留首页状态字段和最近 40 条推送。
- 新增 `history` 命令单独输出 24 小时历史；图表与详细状态按需拉取完整快照。
- version 0.7.4。

### App 性能与刷新
- 首页 10 秒轮询改用轻量快照（约 4KB，对比完整快照约 40KB），历史与详情按需刷新；手动刷新与操作后立即刷新。
- 常驻通知改用轻量快照，并监听亮屏/熄屏广播：熄屏期间不再定时唤醒检查 `isInteractive`，亮屏时立即刷新通知，亮屏期间仍每 60 秒刷新一次。

### 验证
- `go test ./...`、Gradle `assembleRelease`（含 lintVital）通过。
- 真机（SM-S9210 / Android 16）：三标签切换、日志页刷新、设置页开关防抖写入与恢复、FCM 应用统计与筛选、最近推送 10 条、失败状态保留旧数据及「刷新」恢复、推送图表选中高亮跨 10 秒刷新保持、亮屏后常驻通知即时刷新均正常。

## [App 0.6.2 / 守护程序 0.7.3] — 2026-12-16

系统退出夜间省电后立即恢复检测状态，不再等下一轮 3 分钟轮询；App 的 Kotlin 代码没有改动，只是 APK 内置的守护程序换新。

### 守护程序（`daemon/`）
- `night-power-save` 免检测期间用 inotify 监听智能管理器的 `opt_standby.xml`（`IN_CLOSE_WRITE | IN_MOVED_TO`）。三星退出睡眠待机优化并写回 `PREF_KEY_IN_SLEEP_STANDBY_OPTIMIZATION_PERIOD=false` 时，守护程序立即醒来重新判定并更新 `status.json`（短暂持有 5 秒 wakelock 避免中途休眠）；App 首页/通知随后自动刷新。
- 3 分钟唤醒定时器保留作兜底：监听不可用、`ibs_*` 窗口到期等情况仍按原逻辑恢复；手动免检测和 `night_keys` 覆盖分支不受影响。
- 监听只关注 `opt_standby.xml` 的写入完成或原子替换，其他偏好文件变化不会唤醒。

### App
- versionCode 10 / versionName 0.6.2。

### 验证
- 单测 `TestWakeTimerWatchFileChange`：无关文件变化不唤醒，`opt_standby.xml` 变化立即唤醒。
- 真机（SM-S9210，Android 16）：守护程序 0.7.3 进入 `night-power-save` 后，将 `opt_standby.xml` 的标志写回 `false`，`status.json` 在 2.4 秒内更新为 `quiet=false`（此前依赖 3 分钟轮询，手动关闭后实测延迟约 87 秒）；验证后窗口与偏好已恢复为 `0:00–7:00` / `false`。

## [App 0.6.1 / 守护程序 0.7.2] — 2026-12-15

修正 0.6.0 的夜间省电标定错误：上一版把 `secure/restart_nap_after_start` 当成了夜间省电标志，实际它只是 SystemUI 记录的 Doze（熄屏/AOD）状态——设备熄屏走 Doze 时置 1、亮屏清零，白天静止同样会置 1；而且 SystemUI 若在 `sys.boot_completed=1` 前启动，其 `DreamMonitor` 会直接跳过监听，重启后该标志根本不会再更新。

### 守护程序（`daemon/`）
- 夜间省电改为读取三星「智能管理器」的私有偏好文件 `shared_prefs/opt_standby.xml`（`com.samsung.android.sm_cn`，兼容 `com.samsung.android.sm`）里的 `PREF_KEY_IN_SLEEP_STANDBY_OPTIMIZATION_PERIOD`：三星「睡眠待机优化」在 `ibs_*` 时段窗口内且未充电时启动优化会置为 `true`，结束恢复时置回 `false`；同时要求当前时间仍落在 `global` 的 `ibs_*` 窗口内（起止相等或越界视为无效），防止残留状态。
- `config.json` 的 `night_keys` 语义不变：非空时仍按「任一命中」判定，并完全取代内置规则。
- 免检测期间仍按常规 3 分钟轮询（0.7.1 已改）：优化结束或过了窗口后 3 分钟内恢复检查。

### App
- versionCode 9 / versionName 0.6.1。

### 验证
- 真机（SM-S9210，Android 16）：确认 `restart_nap_after_start` 与 Doze 同步，且本次开机后因 SystemUI 早于 boot_completed 启动一直保持 0；充电时三星会直接跳过睡眠待机优化启动，窗口开始时间已过时也不会当天触发。
- 真机正向路径已验证：临时窗口 10:15–10:32，未充电锁屏静置，10:15:03 `opt_standby.xml` 的 `PREF_KEY_IN_SLEEP_STANDBY_OPTIMIZATION_PERIOD` 置为 `true`；10:16:28 `events.log` 记录 `进入免检测（night-power-save）`；`status.json` 为 `quiet=true`、`quiet_reason=night-power-save`、`wakelock=false`，`checks` 停在 5，进入后仍保持 3 分钟轮询间隔。14:10–15:00 窗口再次复验进入（14:15:24）。
- 退出与恢复已验证：手动关闭睡眠待机优化并把时间改回 0:00–7:00 后，`ibs_*` 恢复 `0:00–7:00`、`PREF_KEY_IN_SLEEP_STANDBY_OPTIMIZATION_PERIOD=false`，守护程序恢复 `quiet=false`，`last_check` 回到正常检查，`checks` 正常增长。

## [App 0.6.0 / 守护程序 0.7.1] — 2026-12-15

标定「夜间省电」的识别依据，并修掉两处遗留问题。App 的 Kotlin 代码没有改动，只是 APK 里内置的守护程序和启动脚本换新。

> 注：本节的夜间省电标定有误（该标志只反映设备静止，不反映时段），已在 0.6.1 修正。

### 守护程序（`daemon/`）
- 自动识别夜间省电的识别依据已标定：三星「智能管理器 → 电池优化 → 睡眠待机优化」真正生效时，`secure/restart_nap_after_start` 为 `1`。这个标志在设备静止一段时间后才置位，时段内亮屏解锁会临时解除，窗口结束后要等亮屏才清零，所以它反映的是「此刻是否在省电」而不是时间窗口。普通省电模式（`low_power`）仍然只展示、不触发免检测。
- 夜间省电免检测期间改按常规 3 分钟轮询（原先是 `idle_poll_min` 的 30 分钟）：这个原因没有可算的结束时刻，30 分钟轮询会让守护程序在优化解除后最多再睡半小时。免检测轮只读一个设置项、不取 wakelock，代价可忽略。
- 手动免检测时段不变：仍按「剩余时长与 `idle_poll_min` 的较小值」在结束时刻准点恢复。

### 脚本与构建
- `scripts/start.sh`：`daemon.out` 增加轮转。超过 1MB 时把最后 64KB 存为 `daemon.out.1` 再原地清空，守护进程以追加方式写入，句柄不变；轮转循环每 5 分钟检查一次，随 supervisor 一起退出。
- `build.sh`：`go build` 加 `-buildvcs=false`，避免在 WSL root 或没有 git 的环境里因 `error obtaining VCS status` 构建失败。
- 构建前置条件改为 Go 1.26+：`go.mod` 里的 `go 1.26.0` 是 `golang.org/x/sys v0.49.0` 的要求，降到 1.22 会被 `go mod tidy` 改回。

### App
- versionCode 8 / versionName 0.6.0。

### 验证
- 真机（SM-S9210，Android 16）：标志为 `1` 时进入免检测，`quiet_reason=night-power-save`、`interval_min=3`、`wakelock=false`；亮屏后标志掉回 `0`，29 秒内恢复完整检查。

## [App 0.5.0 / 守护程序 0.7.0] — 2026-12-14

新增检测节奏控制：免检测时段、夜间省电识别、联网受限退避。

### 守护程序（`daemon/`）
- 新增 `/data/adb/fcm-keeper/config.json`，每轮检查开头重读，改设置无需重启；文件缺失或非法时回退默认值，只提示一次。
- 免检测时段：时段内不取 wakelock、不做任何探测、不写历史采样，只更新状态；支持跨零点。免检测期间最多每 `idle_poll_min`（默认 30 分钟）醒来读一次配置，让改设置及时生效。
- 自动识别夜间省电：按「命名空间 + 键 + 命中值」读取系统设置，命中即免检测。普通省电模式（`low_power`）不参与判定，只在状态里展示；识别依据尚未标定，内置列表为空时该开关不生效。
- 联网受限退避：放开后 GMS 仍连不上，或本轮重连失败，间隔按 3→6→12→24→48→60 分钟逐级拉长（上限 `backoff_max_min`）。GMS 仍连不上时改走轻量探测：只做 uid 探测和读取连接状态，不补防火墙、不发心跳、不重连、不换 IP、不写历史采样；探测到恢复后回到正常检查。
- GMS 当前无法联网时不再换 IP，省掉最长 60 秒的 DNS 与 TLS 探测。
- 唤醒定时器改为一次性，每轮用 `Reset` 重新设定间隔。
- `status.json` 新增 `quiet`、`quiet_reason`、`quiet_until`、`night_calibrated`、`power_save`、`backoff_level`、`restricted`、`probe`、`interval_min`、`samsung_self_can_connect`。

### App
- 设置页新增三个开关：免检测时段（含起止时间选择）、自动识别夜间省电、联网受限时间隔自动拉长；改动即时写入 `config.json`，并保留其中的标定数据 `night_keys`。
- 详情页新增【检测节奏】段；免检测或联网受限期间首页显示黄色提示，不再因为未连接而报红。
- versionCode 7 / versionName 0.5.0。

## [守护程序 0.6.0] — 2026-12-13

修复一个可能导致整机重启的问题。App 未改动，仍是 0.4.0。

### 守护程序（`daemon/`）
- 不再用 `dumpsys alarm` 判断三星拦截状态。该命令由 system_server 在持有 `AlarmManagerService` 锁时向管道写出，客户端在熄屏休眠时被冻结后，system_server 会卡在 `write` 上，主线程等锁被 Watchdog 判定为 `Blocked in handler`，最终杀掉 system_server 导致整机重启。现在改为用 `cmd package list packages -U` 取 uid、读 sysfs 电池状态，并以 GMS 的 uid 发一次探测连接来判断是否被拦；网络本身不通时不判定为拦截。
- 所有外部命令加 10 秒硬超时；在 Linux/Android 上命令自成进程组，超时后整组杀掉，保证 `su` 拉起的 `dumpsys` / `nc` 子进程不会变成孤儿继续持有 system_server 的锁。
- `snapshot` 不再现场执行 `dumpsys` 和 uid 探测，只读 `status.json`、`history.jsonl`、`events.log`；`gcm`、`samsung` 字段改由守护程序状态填充，App 每 10 / 60 秒刷新时的开销随之降低。
- 每轮检查只执行一次 `dumpsys activity service GcmService`，历史采样复用同一份结果，不再重复 dump。
- `status.json` 新增 `wakelock`（是否成功持有内核 wakelock）、`connected_at`、`last_close`、`samsung_present`、`samsung_gms_can_connect`。
- 「自动放开拦截」只在确认 GMS 恢复联网后计数，不再把失败的尝试算进去。
- 只在三星机型上调用三星私有的联网管理事务。

## [App 0.4.0 / 守护程序 0.5.0] — 2026-12-01

首个公开版本。

### 守护程序（`daemon/`）
- 每 3 分钟检查一次，使用 `CLOCK_BOOTTIME_ALARM` 定时器，熄屏休眠时也会按时唤醒；每轮检查期间持有最长 90 秒的 wakelock。
- 识别三星国行 `GmsAlarmManager` 的拦截状态。GMS 被拦截时，以 system uid 调用 `INetworkManagementService` 的事务 91 / 92，放开 GMS、Google 配置更新、Google 日历同步（包括分身用户）的 Wi-Fi 和移动数据联网。
- 在 iptables `firewall_f` 链首放行 DNS（53）和 FCM（5228~5230）作为兜底，缺失时自动补上。
- 最近 90 秒没有收到服务器数据时，通过 `MCS_HEARTBEAT` 让 GMS 发心跳；15 秒内没有 Ack，就判定为假在线，用 `ss -K` 销毁连接，再发 `GCM_RECONNECT`。
- 连续 3 次重连失败，或同一地址一小时内假在线 4 次：从多个 DNS 和社区列表收集候选地址，做 TLS 握手测速（校验证书域名），把最快的 3 个写入运行时挂载的 hosts。走 VPN 时不改 hosts。
- 历史记录 `history.jsonl`（采样、推送、断开、自动放开），保留 48 小时。
- 子命令：`daemon`、`once`、`status`、`snapshot`、`probe`、`samsung [fix]`、`fw-ensure`、`fw-clear`、`hosts-clear`、`version`。

### App「FCM 监控」（`app/`）
- 主页：状态卡、今日数字、推送延迟 24 小时散点图、连接与三星拦截 24 小时时间带、最近 5 条推送（带 App 图标）；底部有「详情」「日志」「设置」「关于」。
- 常驻通知显示绿 / 黄 / 红状态。
- 守护程序内置在 APK 里：拿到 root 后自动释放到 `/data/adb/fcm-keeper` 并启动，版本不同时自动替换；开机后在后台探测 root，拿到就自动拉起守护程序。
- App 被杀后台不影响守护程序（已实测强制停止）。

### 已知限制
- 只在 SM-F9760（国行 CHC，Android 17，KernelSU）上验证过。
- 三星的后台任务限制和 wakelock 黑名单不处理（影响日历、通讯录等周期性同步，不影响推送）。
- 耗电量、熄屏长时间运行下的延迟分布还没有系统测量。
