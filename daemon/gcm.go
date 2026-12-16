package main

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	gmsPkg       = "com.google.android.gms"
	gcmService   = "com.google.android.gms/.gcm.GcmService"
	actHeartbeat = "com.google.android.intent.action.MCS_HEARTBEAT"
	actReconnect = "com.google.android.intent.action.GCM_RECONNECT"
)

type Event struct {
	T   time.Time
	Net string
	Msg string
}

type GcmState struct {
	Connected bool
	Host      string
	IP        string
	Port      int
	InUse     string
	VPN       bool
	Events    []Event
}

var (
	evRe    = regexp.MustCompile(`^\s*(\d\d)-(\d\d) (\d\d):(\d\d):(\d\d)\.(\d{3}) net=(-?\d+): (.*)$`)
	connRe  = regexp.MustCompile(`connected=([^/\s]+)/([0-9a-fA-F.:]+),port=(\d+)`)
	inUseRe = regexp.MustCompile(`In-use by client:\s*(.*)$`)
)

// parseGcm 解析 dumpsys GcmService 输出；now/loc 用于补全日志里缺失的年份和时区。
func parseGcm(out string, now time.Time, loc *time.Location) GcmState {
	var st GcmState
	for _, line := range strings.Split(out, "\n") {
		if m := evRe.FindStringSubmatch(line); m != nil {
			mo, _ := strconv.Atoi(m[1])
			d, _ := strconv.Atoi(m[2])
			h, _ := strconv.Atoi(m[3])
			mi, _ := strconv.Atoi(m[4])
			s, _ := strconv.Atoi(m[5])
			ms, _ := strconv.Atoi(m[6])
			y := now.Year()
			// 跨年：12 月的日志在 1 月读到时属于上一年
			if time.Month(mo) > now.Month()+1 {
				y--
			}
			t := time.Date(y, time.Month(mo), d, h, mi, s, ms*1e6, loc)
			st.Events = append(st.Events, Event{T: t, Net: m[7], Msg: m[8]})
			continue
		}
		if strings.Contains(line, "Is client connected:") {
			st.Connected = strings.Contains(line, "true")
		}
		if m := connRe.FindStringSubmatch(line); m != nil {
			st.Host, st.IP = m[1], m[2]
			st.Port, _ = strconv.Atoi(m[3])
		}
		if m := inUseRe.FindStringSubmatch(line); m != nil {
			st.InUse = strings.TrimSpace(m[1])
			st.VPN = strings.Contains(st.InUse, "VPN")
		}
	}
	return st
}

// isServerData 判断事件是否代表「收到了服务器发来的东西」，可用来证明连接是活的。
func isServerData(msg string) bool {
	return strings.HasPrefix(msg, "Received ") || msg == "Connected"
}

// lastServerData 返回最近一次收到服务器数据的时间，没有则为零值。
func (s GcmState) lastServerData() time.Time {
	var t time.Time
	for _, e := range s.Events {
		if isServerData(e.Msg) && e.T.After(t) {
			t = e.T
		}
	}
	return t
}

// findAfter 返回 since 之后第一条满足 pred 的事件。
func (s GcmState) findAfter(since time.Time, pred func(string) bool) (Event, bool) {
	for _, e := range s.Events {
		if !e.T.Before(since) && pred(e.Msg) {
			return e, true
		}
	}
	return Event{}, false
}

type Shell struct {
	loc *time.Location
}

// cmdTimeout 是外部命令的硬超时。system_server 的 dump 会一直写管道直到客户端读走，
// 客户端被冻结（熄屏休眠）时它会卡在 write 上；超时杀掉客户端能让它收到 EPIPE 并及早
// 释放内部的锁，避免拖住主线程被 Watchdog 判定卡死。
const cmdTimeout = 10 * time.Second

func run(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	return runCtx(ctx, name, args...)
}

func runCtx(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/system/bin:/system/xbin:/vendor/bin"}
	cmd.WaitDelay = 2 * time.Second
	setProcAttr(cmd)
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return string(out), fmt.Errorf("%s 超时（%v）", name, cmdTimeout)
	}
	return string(out), err
}

func (sh *Shell) dump() (GcmState, error) {
	out, err := run("/system/bin/dumpsys", "activity", "service", gcmService)
	if err != nil {
		return GcmState{}, fmt.Errorf("dumpsys: %v", err)
	}
	if !strings.Contains(out, "Is client connected") {
		return GcmState{}, fmt.Errorf("dumpsys: GcmService 输出异常（GMS 未运行？）")
	}
	return parseGcm(out, time.Now().In(sh.loc), sh.loc), nil
}

func (sh *Shell) broadcast(action string) error {
	out, err := run("/system/bin/am", "broadcast", "-a", action, "-p", gmsPkg)
	if err != nil {
		return fmt.Errorf("am broadcast %s: %v %s", action, err, strings.TrimSpace(out))
	}
	return nil
}

// killConn 用 ss -K 销毁 GMS 当前的 MCS 连接；ip/port 为空时按 5228 端口兜底。返回被销毁的连接数。
func (sh *Shell) killConn(ip string, port int) int {
	var filters [][]string
	if ip != "" && port > 0 {
		p := fmt.Sprintf(":%d", port)
		dst := ip
		if strings.Contains(ip, ":") {
			dst = "[" + ip + "]"
		} else {
			// 双栈 socket 上 IPv4 地址以 ::ffff: 形式出现
			filters = append(filters, []string{"dst", "[::ffff:" + ip + "]", "dport", "=", p})
		}
		filters = append(filters, []string{"dst", dst, "dport", "=", p})
	} else {
		filters = append(filters, []string{"dport", "=", ":5228"})
	}
	n := 0
	for _, f := range filters {
		args := append([]string{"-K", "-tn", "state", "established"}, f...)
		out, _ := run("/system/bin/ss", args...)
		for _, l := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
			if strings.TrimSpace(l) != "" {
				n++
			}
		}
	}
	return n
}

// localZone 从 `date +%z` 取设备时区偏移；Go 静态二进制在 Android 上拿不到系统时区。
func localZone() *time.Location {
	out, err := run("/system/bin/date", "+%z")
	s := strings.TrimSpace(out)
	if err != nil || len(s) != 5 {
		return time.UTC
	}
	h, _ := strconv.Atoi(s[1:3])
	m, _ := strconv.Atoi(s[3:5])
	off := h*3600 + m*60
	if s[0] == '-' {
		off = -off
	}
	return time.FixedZone(s, off)
}
