# Changelog

格式参照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)。App 和守护程序各自有版本号：App 的 APK 里内置了对应版本的守护程序。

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
