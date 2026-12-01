# 工作原理与验证记录

本文记录 FCM Keeper 依据的事实：每一条要么来自手机上的日志和命令输出，要么来自对系统组件的分析。只能靠推理、没有直接验证的内容会标注「推断」。

测试设备：Galaxy Z Fold8 Ultra（SM-F9760），国行 CHC 固件，Android 17，GMS 26.45，KernelSU。

## 1. 三星国行的 GMS 联网拦截

### 证据

不开代理、拔掉充电器一段时间后，GMS 的连接日志里出现成串的秒级失败，退避时间越拉越长：

```
net=0: Connecting using McsConnection{GcmNetwork{110 Cell(0)}, type=0}
net=0: Failed connection err:3
net=0: Connecting using McsConnection{..., FALLBACK_ALTERNATIVE_HOSTPORT}
net=0: Failed connection err:3
```

同一时刻，以 root 身份连接同一个地址是通的，以 GMS 的 uid 连接则失败。logcat 里能看到 system_server 中的三星组件 `GmsAlarmManager` 的动作：

```
GmsAlarmManager: checkGoogleNetworkByDefault addr: https://www.google.com/
GmsAlarmManager: [GMS-CORE] China or hongkong mode and google network return: -1
GmsAlarmManager: [GMS-CORE] net work google no net
GmsAlarmManager: MSG_DISABLE_GMS_NETWORK_BY_UNCHARGING
GmsAlarmManager: restrictJobsByUid: u=<GMS uid>, restrict=true
```

### 触发条件

对 `com.android.server.alarm.GmsAlarmManager` 的分析表明，它在以下条件**全部满足**时判定「谷歌不可用」：

- 开机时读到 `ro.csc.country_code` 为 `CHINA`（香港模式另有分支）；
- 默认语音卡的 `getSimSerialNumber()` 为空，或以 `8986` / `8985` 开头。境外 SIM 会直接被判定为「谷歌可用」；
- 访问 `https://www.google.com/` 的返回码不是 200、204 或 302。

判定为不可用并且**没在充电**时，它会：

- 调用 `NetworkManagementService.setFirewallRuleWifi/MobileData(uid, false)`，作用于 GMS、Google 配置更新、Google 日历同步这三个 uid，以及它们在分身用户里的对应 uid；
- 调用 `restrictJobsByUid(uid, true)` 限制这些 uid 的后台任务；
- 云端策略 `mPolicyControlSwitch` 的第 3 位为 1 时，把 GMS 加入 wakelock 黑名单。

收到充电广播 `android.os.action.CHARGING` 后会放开，收到 `DISCHARGING` 后重新限制。每 15 到 30 分钟复查一次，亮屏时也会复查。

设备维护里有一个设置项 `spcm_switch`，按代码本应能关闭这套逻辑。但在这个固件里，负责监听它的 ContentObserver 从未注册，所以改这个设置**没有效果**（已实测）。

### 拦截落在哪里

防火墙规则的落点是 iptables 的 `OUTPUT → firewall_f` 链：先用 eBPF 程序 `prog_semUidBPF_skfilter_mobilefw_xtbpf` 匹配 uid（Wi-Fi 下是 `wlanfw`），命中后跳到 `firewall_r`，再执行 `REJECT --reject-with icmp-port-unreachable`。拒绝是立即返回的，所以 GMS 看到的是几毫秒就失败，而不是超时。

触发一次 GMS 重连，这条规则的计数就增加十几个包，平均每包约 64 字节，判断为 DNS 查询。也就是说，GMS 连 `mtalk.google.com` 的域名都解析不了。

### 放开方式的取舍

| 做法 | 结果 | 采用 |
|---|---|---|
| 以 system uid 调 `service call network_management 91/92 i32 <uid> i32 1`（91 = Wi-Fi，92 = 移动数据） | 立即生效且幂等，只影响指定的 uid。必须是 appid 1000：用 root 直接调用会抛出 `Only available to AID_SYSTEM` | **是** |
| 在 `firewall_f` 链首按端口放行 53 和 5228~5230 | 有效。内核没有 `xt_owner`，没法按 uid 放行，只能按端口 | 作为兜底 |
| 以 root 发送假的 `android.os.action.CHARGING` 广播 | 三星会放开，后台任务限制也一起解除。但 JobScheduler、NetworkPolicy 等系统服务也会认为在充电，带「充电时运行」条件的后台任务会在用电池时运行 | 否 |
| 修改 `ro.csc.country_code` 让中国模式不启用 | 只能在 system_server 启动前改，而且影响几十个三星组件 | 否 |
| 用 LSPosed hook `checkGoogleNetwork` | 需要在开机时注入 system_server，临时 root 做不到 | 否 |

后台任务限制不处理。被限制的是日历、通讯录、Fitness 等周期性同步，在测试设备上共 65 个任务，没有一个要求充电才能运行。它们插上电就会补跑，不影响推送。

## 2. 推送长连接

### 心跳与假在线

- 以 root 发送 `com.google.android.intent.action.MCS_HEARTBEAT`（指定 `-p com.google.android.gms`），GMS 会立刻发一次客户端心跳，约 0.2 秒收到 Ack：`Sent Client HB` → `Received Client HB Ack`。GMS 对手动心跳有频率限制：间隔约 35 秒会被忽略，间隔 2 分 20 秒可以触发。守护程序每 3 分钟检查一次，并且只在最近 90 秒没收到服务器数据时才发心跳。
- **用 iptables 丢弃当前连接的数据包来模拟假在线：** GMS 发出心跳后一直收不到 Ack，但仍然显示已连接，直到 142 秒后才自己断开重连。而移动网络下 GMS 的心跳间隔是 840 秒，所以最坏情况下要将近 16 分钟才能发现连接已断。
- 用系统自带的 `ss -K` 销毁这条连接，GMS 会马上察觉，1 到 9 秒内重连。`GCM_RECONNECT` 广播只在连接已断开时起作用，可以让已排定的重连立刻执行；连接正常时它什么都不做。

守护程序的做法：发心跳，等 15 秒；没有 Ack 并且确认 GMS 确实发出了心跳，就判定为假在线，执行 `ss -K` 加 `GCM_RECONNECT`。

### 能否直连

- `mtalk.google.com` 经境外 DNS 解析时**没有被污染**，返回真实的 `*.188` 地址。
- 在联通宽带上，对 23 个 `.188` 地址做 TLS 握手（SNI 为 `mtalk.google.com`），22 个在 5228、5229、5230、443 四个端口上都成功。**对照组**：在同一个地址上把 SNI 换成 `www.google.com` 会被重置，换成 `www.youtube.com` 会超时，说明这条线路确实有过滤，只是 mtalk 不在名单里。
- 在联通移动网络上直连成功，推送延迟 0.1 秒。观察期内有一条连接在 264 秒后被对端关闭，关闭前约 40 秒处于假在线状态，下一条连接持续了 24 分钟以上。
- 地址可能逐个被封，Google 也会更换地址。守护程序会在一个地址连续失败，或一小时内多次假在线时，从多个 DNS 解析结果和社区列表 [fcm-hosts-next](https://github.com/cagedbird043/fcm-hosts-next) 中重新挑选。

## 3. 实测数据

| 场景 | 结果 |
|---|---|
| Wi-Fi（经网关代理）+ 充电，过夜 12 小时 | 113 条推送，中位延迟 0.1 秒；超过 60 秒的 4 条，其中 2 条为 NORMAL 优先级（系统允许延后投递） |
| 移动网络 + VPN + 电池 + 熄屏，2 小时 | 连接一次未断，25 条推送全部在 1 秒内送达 |
| 不开代理 + 电池（未启用本工具） | 约 35 分钟后三星拦截生效，GMS 完全连不上 |
| 不开代理 + 电池（启用本工具） | 拦截被自动放开；模拟三星重新拦截后，下一轮检查自动恢复，连接没断 |
| 强制停止「FCM 监控」App | 守护进程不受影响（它位于根 cgroup，不在 App 的进程组里），FCM 连接正常，心跳正常 |

尚未系统验证的：熄屏深度休眠下长时间运行的推送延迟分布、耗电量、真实插拔充电器后的自动恢复。

## 4. 其他发现

- 「被丢弃」：GMS 日志中的 `Failed to broadcast to stopped app <pkg>`。App 处于 stopped 状态（被强制停止、被放进深度休眠、装上后从没打开过）时，系统不允许推送唤醒它，这条消息就此丢失。
- 微信等应用进程存活时用自己的长连接收消息，不经过 FCM。
- v2rayNG 的「Hev TUN 读写超时」默认 300 秒，比 GMS 的心跳间隔还短，会让推送连接每 5 分钟断一次。走代理的用户建议把它调到 1800 秒以上。
