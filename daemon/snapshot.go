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
	Time          int64       `json:"time"`
	DaemonRunning bool        `json:"daemon_running"`
	DaemonPid     int         `json:"daemon_pid"`
	Disabled      bool        `json:"disabled"`
	Status        *Status     `json:"status,omitempty"`
	Gcm           SnapGcm     `json:"gcm"`
	Samsung       SnapSam     `json:"samsung"`
	FwRules       int         `json:"fw_rules"`
	Pushes        []SnapPush  `json:"pushes"`
	Events        []string    `json:"events"`
	History       SnapHistory `json:"history"`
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

func snapshot(cfg Config) Snapshot {
	sh := &Shell{loc: localZone()}
	s := Snapshot{Time: time.Now().Unix(), Pushes: []SnapPush{}, Events: tailLines(cfg.Dir+"/events.log", 30)}
	s.DaemonPid, s.DaemonRunning = daemonPid(cfg.Dir)
	if _, err := os.Stat(cfg.Dir + "/disable"); err == nil {
		s.Disabled = true
	}
	if b, err := os.ReadFile(cfg.Dir + "/status.json"); err == nil {
		var st Status
		if json.Unmarshal(b, &st) == nil {
			s.Status = &st
		}
	}
	if g, err := sh.dump(); err != nil {
		s.Gcm.Error = err.Error()
	} else {
		s.Gcm = SnapGcm{OK: true, Connected: g.Connected, Host: g.Host, IP: g.IP, Port: g.Port, Network: g.InUse, VPN: g.VPN}
		for _, e := range g.Events {
			switch {
			case e.Msg == "Connected":
				s.Gcm.ConnectedAt = e.T.Unix()
			case strings.HasPrefix(e.Msg, "Close "):
				s.Gcm.LastClose = e.T.Format("15:04:05") + " " + e.Msg
			}
		}
		if t := g.lastServerData(); !t.IsZero() {
			s.Gcm.LastServerRx = t.Unix()
		}
		s.Pushes = pushesFrom(g.Events, 40)
	}
	if sa, err := sh.samsungGms(); err == nil && sa.Present {
		s.Samsung = SnapSam{Present: true, Limit: sa.Limit, Charging: sa.Charging}
		if sa.GmsUid > 0 {
			s.Samsung.GmsCanConn = uidCanConnect(sa.GmsUid)
		}
	}
	s.FwRules = countFwRules()
	s.History = (&History{path: cfg.Dir + "/history.jsonl"}).snapshot(24 * time.Hour)
	return s
}
