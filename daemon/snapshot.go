package main

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Snapshot 是给监控 App 用的一次性汇总，由 `fcm-keeper snapshot` 输出为 JSON。
type Snapshot struct {
	Time          int64        `json:"time"`
	DaemonRunning bool         `json:"daemon_running"`
	DaemonPid     int          `json:"daemon_pid"`
	Disabled      bool         `json:"disabled"`
	Status        *Status      `json:"status,omitempty"`
	Gcm           SnapGcm      `json:"gcm"`
	Samsung       SnapSam      `json:"samsung"`
	FwRules       int          `json:"fw_rules,omitempty"`
	Pushes        []SnapPush   `json:"pushes"`
	Events        []string     `json:"events,omitempty"`
	History       *SnapHistory `json:"history,omitempty"`
}

type SnapGcm struct {
	OK           bool   `json:"ok"`
	Error        string `json:"error,omitempty"`
	Connected    bool   `json:"connected"`
	Host         string `json:"host"`
	IP           string `json:"ip"`
	Port         int    `json:"port"`
	Network      string `json:"network"`
	VPN          bool   `json:"vpn"`
	ConnectedAt  int64  `json:"connected_at"`
	LastServerRx int64  `json:"last_server_rx"`
	LastClose    string `json:"last_close,omitempty"`
}

type SnapSam struct {
	Present    bool `json:"present"`
	Limit      bool `json:"limit"`
	Charging   bool `json:"charging"`
	GmsCanConn bool `json:"gms_can_connect"`
}

type SnapPush struct {
	ID      string  `json:"-"`
	T       int64   `json:"t"`
	Pkg     string  `json:"pkg"`
	DelayS  float64 `json:"delay_s"`
	Dropped bool    `json:"dropped"`
}

var (
	recvRe = regexp.MustCompile(`^Received (\S+) 0:(\d{16})%`)
	failRe = regexp.MustCompile(`^Failed to broadcast to stopped app \S+ \(id=0:(\d{16})%`)
)

// pushesFrom 从事件时间线提取推送：延迟 = 收到时间 − 消息 ID 里的服务器时间戳（微秒）。
func pushesFrom(evs []Event, max int) []SnapPush {
	dropped := map[string]bool{}
	for _, e := range evs {
		if m := failRe.FindStringSubmatch(e.Msg); m != nil {
			dropped[m[1]] = true
		}
	}
	var out []SnapPush
	for _, e := range evs {
		m := recvRe.FindStringSubmatch(e.Msg)
		if m == nil {
			continue
		}
		us, _ := strconv.ParseInt(m[2], 10, 64)
		d := float64(e.T.UnixMicro()-us) / 1e6
		if d < 0 {
			d = 0
		}
		out = append(out, SnapPush{ID: m[2], T: e.T.Unix(), Pkg: m[1], DelayS: float64(int(d*10)) / 10, Dropped: dropped[m[2]]})
	}
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

func tailLines(path string, n int) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return []string{}
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

func daemonPid(dir string) (int, bool) {
	b, err := os.ReadFile(dir + "/lock")
	if err != nil {
		return 0, false
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid <= 0 {
		return 0, false
	}
	return pid, syscall.Kill(pid, 0) == nil
}

func countFwRules() int {
	n := 0
	for _, bin := range []string{"/system/bin/iptables", "/system/bin/ip6tables"} {
		out, _ := run(bin, "-w", "-S", fwChain)
		n += strings.Count(out, "--comment "+fwComment)
	}
	return n
}

// snapshotBase 只读守护程序写好的文件，不执行 dumpsys / su 探测：客户端在 dump 期间被冻结
// （熄屏休眠）时，system_server 会卡在写管道上，可能被 Watchdog 判定主线程卡死并重启。
func snapshotBase(cfg Config) Snapshot {
	s := Snapshot{Time: time.Now().Unix(), Pushes: []SnapPush{}}
	s.DaemonPid, s.DaemonRunning = daemonPid(cfg.Dir)
	if _, err := os.Stat(cfg.Dir + "/disable"); err == nil {
		s.Disabled = true
	}
	if b, err := os.ReadFile(cfg.Dir + "/status.json"); err == nil {
		var st Status
		if json.Unmarshal(b, &st) == nil {
			s.Status = &st
			s.Gcm = SnapGcm{OK: true, Connected: st.Connected, Host: st.Host, IP: st.IP, Port: st.Port,
				Network: st.Network, VPN: st.VPN, ConnectedAt: st.ConnectedAt, LastClose: st.LastClose}
			if !st.LastServerRx.IsZero() {
				s.Gcm.LastServerRx = st.LastServerRx.Unix()
			}
			s.Samsung = SnapSam{Present: st.SamsungPresent, Limit: st.SamsungLimit,
				Charging: st.SamsungCharging, GmsCanConn: st.SamsungGmsOK}
		}
	}
	if s.Status == nil {
		s.Gcm.Error = "守护程序尚未写入状态"
		sa := samsungState()
		s.Samsung = SnapSam{Present: sa.Present, Limit: sa.Limit, Charging: sa.Charging, GmsCanConn: sa.GmsOK}
	}
	// 推送列表来自历史文件（守护程序每轮检查时落盘），不再现场 dumpsys；
	// 最多带 40 条，够首页和通知判断「最近是否延迟」。
	s.Pushes = (&History{path: cfg.Dir + "/history.jsonl"}).pushes(24*time.Hour, 40)
	return s
}

// snapshot 是完整快照：包含端口规则、事件和 24 小时历史，供详情页/手动刷新按需调用。
func snapshot(cfg Config) Snapshot {
	s := snapshotBase(cfg)
	s.FwRules = countFwRules()
	s.Events = tailLines(cfg.Dir+"/events.log", 30)
	h := (&History{path: cfg.Dir + "/history.jsonl"}).snapshot(24 * time.Hour)
	s.History = &h
	return s
}

// snapshotLight 只含首页状态所需字段，跳过 iptables 计数、事件日志与历史大数组。
func snapshotLight(cfg Config) Snapshot {
	return snapshotBase(cfg)
}
