package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const version = "0.7.5"

type Config struct {
	Interval      time.Duration // 检查周期
	FreshWindow   time.Duration // 这段时间内收到过服务器数据就视为存活，不再发心跳
	AckWait       time.Duration // 发心跳后等 Ack 的时间
	ReconnectWait time.Duration // 强制重连后等 Connected 的时间
	FailSwitch    int           // 连续重连失败多少次后换 IP
	DropSwitch    int           // 同一 IP 一小时内被判死多少次后换 IP
	AutoHosts     bool
	Dir           string
}

func defaultConfig() Config {
	return Config{
		Interval:      3 * time.Minute,
		FreshWindow:   90 * time.Second,
		AckWait:       15 * time.Second,
		ReconnectWait: 20 * time.Second,
		FailSwitch:    3,
		DropSwitch:    4,
		AutoHosts:     true,
		Dir:           "/data/adb/fcm-keeper",
	}
}

type Status struct {
	Version         string    `json:"version"`
	Updated         time.Time `json:"updated"`
	Connected       bool      `json:"connected"`
	Host            string    `json:"host"`
	IP              string    `json:"ip"`
	Port            int       `json:"port"`
	Network         string    `json:"network"`
	VPN             bool      `json:"vpn"`
	LastServerRx    time.Time `json:"last_server_rx"`
	LastCheck       string    `json:"last_check"`
	Wakeable        bool      `json:"wakeable_timer"`
	Checks          int       `json:"checks"`
	Heartbeats      int       `json:"heartbeats"`
	Zombies         int       `json:"zombies"`
	Reconnects      int       `json:"reconnects"`
	ReconnectFail   int       `json:"reconnect_fail"`
	FirewallFixes   int       `json:"firewall_fixes"`
	SamsungLimit    bool      `json:"samsung_limit"`
	SamsungCharging bool      `json:"samsung_charging"`
	SamsungUnblocks int       `json:"samsung_unblocks"`
	SamsungPresent  bool      `json:"samsung_present"`
	SamsungGmsOK    bool      `json:"samsung_gms_can_connect"`
	SamsungSelfOK   bool      `json:"samsung_self_can_connect"`
	Quiet           bool      `json:"quiet"`
	QuietReason     string    `json:"quiet_reason,omitempty"`
	QuietUntil      string    `json:"quiet_until,omitempty"`
	NightCalibrated bool      `json:"night_calibrated"`
	PowerSave       bool      `json:"power_save"`
	BackoffLevel    int       `json:"backoff_level"`
	Restricted      bool      `json:"restricted"`
	Probe           bool      `json:"probe"`
	IntervalMin     int       `json:"interval_min"`
	ConnectedAt     int64     `json:"connected_at,omitempty"`
	LastClose       string    `json:"last_close,omitempty"`
	WakeLock        bool      `json:"wakelock"`
	HostsIPs        []string  `json:"hosts_ips,omitempty"`
}

type Keeper struct {
	cfg       Config
	fc        FileConfig
	sh        *Shell
	st        Status
	consecErr int
	drops     map[string][]time.Time
	logf      *os.File
	hist      *History

	level       int    // 退避等级，每受限一轮 +1
	restricted  bool   // 上一轮判定为联网受限
	light       bool   // GMS 放开后仍连不上，后续改走轻量探测
	roundFailed bool   // 本轮重连是否失败
	cfgWarned   bool   // 配置读取失败只提示一次
	quietLogged string // 免检测原因变化时才记日志
}

func (k *Keeper) log(format string, a ...any) {
	line := time.Now().In(k.sh.loc).Format("2006-01-02 15:04:05") + " " + fmt.Sprintf(format, a...) + "\n"
	if k.logf != nil {
		if fi, err := k.logf.Stat(); err == nil && fi.Size() > 2<<20 {
			k.logf.Close()
			os.Rename(k.cfg.Dir+"/events.log", k.cfg.Dir+"/events.log.1")
			k.logf, _ = os.OpenFile(k.cfg.Dir+"/events.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		}
		k.logf.WriteString(line)
	}
	os.Stderr.WriteString(line)
}

func (k *Keeper) saveStatus() {
	k.st.Updated = time.Now()
	b, _ := json.MarshalIndent(k.st, "", "  ")
	tmp := k.cfg.Dir + "/status.json.tmp"
	if os.WriteFile(tmp, b, 0644) == nil {
		os.Rename(tmp, k.cfg.Dir+"/status.json")
	}
}

func (k *Keeper) observe(g GcmState) {
	k.st.Connected, k.st.Host, k.st.IP, k.st.Port = g.Connected, g.Host, g.IP, g.Port
	k.st.Network, k.st.VPN = g.InUse, g.VPN
	if t := g.lastServerData(); t.After(k.st.LastServerRx) {
		k.st.LastServerRx = t
	}
	var closeMsg string
	var closeT time.Time
	for _, e := range g.Events {
		switch {
		case e.Msg == "Connected":
			if e.T.Unix() > k.st.ConnectedAt {
				k.st.ConnectedAt = e.T.Unix()
			}
		case strings.HasPrefix(e.Msg, "Close "):
			if e.T.After(closeT) {
				closeT, closeMsg = e.T, e.T.Format("15:04:05")+" "+e.Msg
			}
		}
	}
	if closeMsg != "" {
		k.st.LastClose = closeMsg
	}
}

// waitFor 轮询 GcmService，直到 since 之后出现满足 pred 的事件或超时。
func (k *Keeper) waitFor(since time.Time, timeout time.Duration, pred func(string) bool) (Event, GcmState, bool) {
	deadline := time.Now().Add(timeout)
	var g GcmState
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		var err error
		if g, err = k.sh.dump(); err != nil {
			continue
		}
		if e, ok := g.findAfter(since, pred); ok {
			return e, g, true
		}
	}
	return Event{}, g, false
}

// cycle 是一次完整检查：近期有数据→跳过；否则发心跳，没有 Ack 就判定假在线并强制重连。
// 返回本轮最新的 GcmState、三星状态，以及 dump 是否成功（失败时不记录历史采样）。
func (k *Keeper) cycle() (GcmState, SamsungGms, bool) {
	k.st.Checks++
	k.roundFailed = false
	if n, err := ensureFirewall(); err != nil {
		k.log("ERROR 放行规则写入失败：%v", err)
	} else if n > 0 {
		k.st.FirewallFixes += n
		k.log("补上三星防火墙放行规则 %d 条", n)
	}
	sam := k.fixSamsung()
	g, err := k.sh.dump()
	if err != nil {
		k.st.LastCheck = "error: " + err.Error()
		k.log("ERROR %v", err)
		return GcmState{}, sam, false
	}
	k.observe(g)
	if !g.Connected {
		k.log("未连接（网络 %s），尝试重连", g.InUse)
		return k.reconnect(g, "not-connected"), sam, true
	}
	if age := time.Since(g.lastServerData()); age < k.cfg.FreshWindow {
		k.st.LastCheck = fmt.Sprintf("alive: %ds 前收到过数据", int(age.Seconds()))
		return g, sam, true
	}
	t0 := time.Now().Add(-500 * time.Millisecond)
	if err := k.sh.broadcast(actHeartbeat); err != nil {
		k.log("ERROR %v", err)
		return g, sam, true
	}
	k.st.Heartbeats++
	if _, g2, ok := k.waitFor(t0, k.cfg.AckWait, func(m string) bool {
		return strings.HasPrefix(m, "Received Client HB Ack") || isServerData(m)
	}); ok {
		k.observe(g2)
		k.consecErr = 0
		k.st.LastCheck = "alive: 心跳已确认"
		return g2, sam, true
	} else {
		k.observe(g2)
		if _, sent := g2.findAfter(t0, func(m string) bool { return strings.HasPrefix(m, "Sent Client HB") }); !sent {
			k.st.LastCheck = "skip: GMS 未执行心跳（限频）"
			k.log("心跳未被 GMS 执行（可能限频），本轮跳过")
			return g2, sam, true
		}
	}
	k.st.Zombies++
	k.recordDrop(g.IP)
	k.log("假在线：%s/%s:%d 心跳 %ds 无 Ack，强制重连", g.Host, g.IP, g.Port, int(k.cfg.AckWait.Seconds()))
	return k.reconnect(g, "zombie"), sam, true
}

func (k *Keeper) reconnect(g GcmState, reason string) GcmState {
	t0 := time.Now().Add(-500 * time.Millisecond)
	killed := 0
	if g.Connected {
		killed = k.sh.killConn(g.IP, g.Port)
	}
	time.Sleep(300 * time.Millisecond)
	_ = k.sh.broadcast(actReconnect)
	k.st.Reconnects++
	e, g2, ok := k.waitFor(t0, k.cfg.ReconnectWait, func(m string) bool { return m == "Connected" })
	k.observe(g2)
	k.roundFailed = !ok
	if ok {
		k.consecErr = 0
		k.st.LastCheck = "reconnected(" + reason + ")"
		k.log("重连成功（%s，销毁 %d 个 socket）用时 %.1fs → %s/%s:%d", reason, killed,
			e.T.Sub(t0).Seconds(), g2.Host, g2.IP, g2.Port)
		return g2
	}
	k.consecErr++
	k.st.ReconnectFail++
	k.st.LastCheck = fmt.Sprintf("reconnect-failed(%s) 连续 %d 次", reason, k.consecErr)
	k.log("重连失败（%s，销毁 %d 个 socket），连续失败 %d 次", reason, killed, k.consecErr)
	if k.consecErr >= k.cfg.FailSwitch {
		k.switchIP("连续重连失败", map[string]bool{g.IP: true})
	}
	return g2
}

func (k *Keeper) recordDrop(ip string) {
	if ip == "" {
		return
	}
	cut := time.Now().Add(-time.Hour)
	var keep []time.Time
	for _, t := range k.drops[ip] {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	keep = append(keep, time.Now())
	k.drops[ip] = keep
	if len(keep) >= k.cfg.DropSwitch {
		k.switchIP(fmt.Sprintf("%s 一小时内假在线 %d 次", ip, len(keep)), map[string]bool{ip: true})
		k.drops[ip] = nil
	}
}

func (k *Keeper) switchIP(why string, exclude map[string]bool) {
	if !k.st.SamsungGmsOK {
		k.log("需要换 IP（%s），但 GMS 当前无法联网，换 IP 无意义，跳过", why)
		return
	}
	if !k.cfg.AutoHosts {
		k.log("需要换 IP（%s），但自动 hosts 已关闭", why)
		return
	}
	if k.st.VPN {
		k.log("需要换 IP（%s），但当前走 VPN，不改 hosts", why)
		return
	}
	k.log("开始换 IP：%s", why)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cands := candidates(ctx)
	res := probeAll(cands, exclude)
	k.log("候选 %d 个，可用 %d 个", len(cands), len(res))
	if len(res) == 0 {
		return
	}
	var ips []string
	for i := 0; i < len(res) && i < 3; i++ {
		ips = append(ips, res[i].IP)
		k.log("  选用 %s %dms", res[i].IP, res[i].Latency.Milliseconds())
	}
	if err := applyHosts(k.cfg.Dir, ips); err != nil {
		k.log("ERROR 写 hosts 失败：%v", err)
		return
	}
	k.st.HostsIPs = ips
	k.consecErr = 0
	g, _ := k.sh.dump()
	k.reconnect(g, "hosts-switched")
}

// recordHistory 用本轮已经取到的状态采样一次，供 App 画 24 小时图表；不再重复执行 dumpsys。
func (k *Keeper) recordHistory(g GcmState, sam SamsungGms) {
	if k.hist == nil {
		return
	}
	k.hist.record(g, sam, sam.GmsOK)
}

// reloadConfig 每轮重读 config.json，改设置无需重启守护程序。
func (k *Keeper) reloadConfig() {
	fc, ok := loadFileConfig(k.cfg.Dir)
	k.fc = fc
	k.st.NightCalibrated = len(fc.NightKeys) > 0 || isSamsung()
	k.st.PowerSave = powerSaveMode()
	if !ok && !k.cfgWarned {
		k.cfgWarned = true
		k.log("WARN 未读到有效的 config.json，使用默认设置")
	}
}

// inQuietWindow 判断当前是否落在手动设置的免检测时段内。
func (k *Keeper) inQuietWindow(now time.Time) bool {
	s, e, ok := k.fc.quietMinutes()
	return ok && inQuiet(now, s, e)
}

// enterQuiet 进入免检测：只记录状态，不取 wakelock、不做任何探测。
func (k *Keeper) enterQuiet(reason, until string) {
	k.st.Quiet, k.st.QuietReason, k.st.QuietUntil = true, reason, until
	k.st.WakeLock, k.st.Probe = false, false
	k.st.LastCheck = "quiet: " + reason
	if k.quietLogged != reason {
		k.quietLogged = reason
		if until != "" {
			k.log("进入免检测时段（%s），%s 之前不检测", reason, until)
		} else {
			k.log("进入免检测（%s）", reason)
		}
	}
}

// updateBackoff 按本轮结果更新退避：放开后 GMS 仍连不上或重连失败即视为受限。
// 普通省电模式下放开通常能成功，因此不会误退避。
func (k *Keeper) updateBackoff(sam SamsungGms) {
	switch {
	case !sam.GmsOK:
		k.level++
		k.restricted, k.light = true, true
		k.log("联网受限：放开后 GMS 仍无法联网（整机可联网=%v），转轻量探测，退避 level %d", sam.SelfOK, k.level)
	case k.roundFailed:
		k.level++
		k.restricted, k.light = true, false
		k.log("重连失败，退避 level %d", k.level)
	default:
		k.level, k.restricted, k.light = 0, false, false
	}
}

// probeRound 是退避期间的轻量探测：只读状态，不补防火墙、不发心跳、不重连、不换 IP。
func (k *Keeper) probeRound() {
	sa := samsungState()
	k.applySamsung(sa)
	k.st.Checks++
	k.st.Probe = true
	if sa.GmsOK {
		k.level, k.restricted, k.light = 0, false, false
		k.st.LastCheck = "probe: 联网已恢复"
		k.log("轻量探测：GMS 已能联网，下一轮恢复正常检查")
		return
	}
	k.level++
	k.restricted = true
	k.st.LastCheck = fmt.Sprintf("probe: 受限中（level %d）", k.level)
}

// nextInterval 返回下一轮检查的间隔。
func (k *Keeper) nextInterval() time.Duration {
	if !k.fc.BackoffEnabled || k.level <= 0 {
		return k.cfg.Interval
	}
	return backoffInterval(k.cfg.Interval, time.Duration(k.fc.BackoffMaxMin)*time.Minute, k.level)
}

func lockSingle(dir string) (*os.File, error) {
	f, err := os.OpenFile(dir+"/lock", os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("已有实例在运行")
	}
	f.Truncate(0)
	fmt.Fprintf(f, "%d\n", os.Getpid())
	return f, nil
}

func daemon(cfg Config) error {
	if err := os.MkdirAll(cfg.Dir, 0755); err != nil {
		return err
	}
	lock, err := lockSingle(cfg.Dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	k := &Keeper{cfg: cfg, sh: &Shell{loc: localZone()}, drops: map[string][]time.Time{}}
	k.logf, _ = os.OpenFile(cfg.Dir+"/events.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	k.st.Version = version
	k.hist = openHistory(cfg.Dir)
	if b, err := os.ReadFile(cfg.Dir + "/hosts"); err == nil && mountedByUs(cfg.Dir+"/hosts") {
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) == 2 && f[1] == "mtalk.google.com" {
				k.st.HostsIPs = []string{f[0]}
			}
		}
	}
	wt, err := newWakeTimer(cfg.Interval)
	if err != nil {
		return err
	}
	k.st.Wakeable = wt.Wakeable
	k.st.SamsungPresent = isSamsung()
	k.log("启动 v%s pid=%d 周期=%s 唤醒定时器=%v", version, os.Getpid(), cfg.Interval, wt.Wakeable)
	wakeWarned := false
	lastZone := time.Now()
	for {
		if time.Since(lastZone) > time.Hour {
			k.sh.loc, lastZone = localZone(), time.Now()
		}
		k.reloadConfig()
		now := time.Now().In(k.sh.loc)
		idle := time.Duration(k.fc.IdlePollMin) * time.Minute
		next := k.cfg.Interval
		watchStandby := false
		k.st.Probe = false
		switch {
		case k.fc.QuietEnabled && k.inQuietWindow(now):
			s, e, _ := k.fc.quietMinutes()
			k.enterQuiet("manual", k.fc.QuietEnd)
			next = quietRemaining(now, s, e)
			if idle < next {
				next = idle
			}
		case k.fc.NightAutoEnabled && nightPowerSave(k.fc.NightKeys, now):
			k.enterQuiet("night-power-save", "")
			// 内置三星识别时监听 opt_standby.xml，系统退出优化会立即醒来；
			// 同时按常规周期轮询兜底（监测不可用或窗口到期时不至于长期停留在免检测）。
			next = k.cfg.Interval
			watchStandby = len(k.fc.NightKeys) == 0
		default:
			if k.st.Quiet {
				k.log("退出免检测（%s），恢复正常检查", k.quietLogged)
			}
			k.quietLogged = ""
			k.st.Quiet, k.st.QuietReason, k.st.QuietUntil = false, "", ""
			if _, err := os.Stat(cfg.Dir + "/disable"); err == nil {
				k.st.LastCheck = "disabled"
			} else if k.fc.BackoffEnabled && k.light {
				k.st.WakeLock = acquireWakeLock(30 * time.Second)
				k.probeRound()
			} else {
				k.st.WakeLock = acquireWakeLock(90 * time.Second)
				if !k.st.WakeLock && !wakeWarned {
					wakeWarned = true
					k.log("WARN 无法持有 wakelock，休眠时的检查可能被打断")
				}
				if g, sam, ok := k.cycle(); ok {
					k.recordHistory(g, sam)
					if k.fc.BackoffEnabled {
						k.updateBackoff(sam)
					} else {
						k.level, k.restricted, k.light = 0, false, false
					}
				}
			}
			next = k.nextInterval()
		}
		k.st.BackoffLevel, k.st.Restricted = k.level, k.restricted
		k.st.IntervalMin = int(next / time.Minute)
		k.saveStatus()
		releaseWakeLock()
		wt.WatchStandby(watchStandby)
		if err := wt.Reset(next); err != nil {
			return err
		}
		if _, err := wt.Wait(); err != nil {
			return err
		}
	}
}

func main() {
	cfg := defaultConfig()
	cmd := "daemon"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "daemon":
		err = daemon(cfg)
	case "once":
		k := &Keeper{cfg: cfg, sh: &Shell{loc: localZone()}, drops: map[string][]time.Time{}}
		k.cycle()
		b, _ := json.MarshalIndent(k.st, "", "  ")
		fmt.Println(string(b))
	case "status":
		b, e := os.ReadFile(cfg.Dir + "/status.json")
		err = e
		fmt.Println(string(b))
	case "probe":
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		c := candidates(ctx)
		fmt.Printf("候选 %d 个\n", len(c))
		for _, r := range probeAll(c, nil) {
			fmt.Printf("%-16s %4dms\n", r.IP, r.Latency.Milliseconds())
		}
	case "samsung":
		k := &Keeper{cfg: cfg, sh: &Shell{loc: localZone()}, drops: map[string][]time.Time{}}
		var sa SamsungGms
		if len(os.Args) > 2 && os.Args[2] == "fix" {
			sa = k.fixSamsung()
			fmt.Println("fixed:", sa.GmsOK)
		} else {
			sa = samsungState()
		}
		fmt.Printf("present=%v limit=%v charging=%v gms_uid=%d uids=%v gms_can_connect=%v self_can_connect=%v\n",
			sa.Present, sa.Limit, sa.Charging, sa.GmsUid, sa.Uids, sa.GmsOK, sa.SelfOK)
	case "snapshot":
		if len(os.Args) > 2 && os.Args[2] == "light" {
			b, _ := json.Marshal(snapshotLight(cfg))
			fmt.Println(string(b))
		} else {
			b, _ := json.Marshal(snapshot(cfg))
			fmt.Println(string(b))
		}
	case "history":
		h := (&History{path: cfg.Dir + "/history.jsonl"}).snapshot(24 * time.Hour)
		b, _ := json.Marshal(h)
		fmt.Println(string(b))
	case "fw-ensure":
		n, e := ensureFirewall()
		err = e
		fmt.Printf("补上 %d 条\n", n)
	case "fw-clear":
		fmt.Printf("删除 %d 条\n", clearFirewall())
	case "hosts-clear":
		err = applyHosts(cfg.Dir, nil)
	case "version":
		fmt.Println(version)
	default:
		err = fmt.Errorf("用法: fcm-keeper [daemon|once|status|snapshot [light]|history|probe|samsung [fix]|fw-ensure|fw-clear|hosts-clear|version]")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fcm-keeper:", err)
		os.Exit(1)
	}
}
