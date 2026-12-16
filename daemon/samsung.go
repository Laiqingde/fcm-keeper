package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 三星国行 GmsAlarmManager 在「未充电 + 访问不了 www.google.com」时，通过
// NetworkManagementService.setFirewallRuleWifi/MobileData(uid, false) 切断 GMS、
// 配置更新、日历同步的联网。这里以 system uid 调同一个 binder 接口把它们放开，
// 不伪造充电状态，也不影响其他 App。
//
// 状态判断不读 `dumpsys alarm`：该命令由 system_server 在持有 AlarmManagerService
// 锁的情况下向管道写出，客户端熄屏被冻结时会卡住 system_server 的主线程，被 Watchdog
// 判定为 Blocked in handler 后杀掉 system_server，整机重启。改为查包名 uid、读 sysfs
// 充电状态，并以 GMS 的 uid 发一个探测连接判断是否被拦。

const (
	txFirewallWifi   = 91 // INetworkManagementService.setFirewallRuleWifi
	txFirewallMobile = 92 // INetworkManagementService.setFirewallRuleMobileData
	probeAddr        = "223.5.5.5"
	probePort        = "443"
	batteryStatus    = "/sys/class/power_supply/battery/status"
)

var (
	samsungPkgs = []string{gmsPkg, "com.google.android.configupdater", "com.google.android.calendar"}
	parcelOK    = regexp.MustCompile(`Parcel\(\s*00000000\s+'\.\.\.\.'\s*\)`)
	uidFieldRe  = regexp.MustCompile(`\buid:(\d+)`)
)

type SamsungGms struct {
	Present  bool
	Limit    bool
	Charging bool
	GmsUid   int
	Uids     []int
	GmsOK    bool // 以 GMS 的 uid 能连上外网
	SelfOK   bool // root 自己能连上外网；false 表示整机断网而不是被拦
}

// parsePackageUids 解析 `cmd package list packages -U` 的输出，返回包名 → uid。
func parsePackageUids(out string) map[string]int {
	m := map[string]int{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		name := strings.TrimPrefix(f[0], "package:")
		for _, kv := range f[1:] {
			if v := uidFieldRe.FindStringSubmatch(kv); v != nil {
				if uid, err := strconv.Atoi(v[1]); err == nil {
					m[name] = uid
				}
			}
		}
	}
	return m
}

// uidsFrom 取出 GMS 及相关包的 uid（GMS 在前），顺序固定便于日志阅读。
func uidsFrom(m map[string]int) (int, []int) {
	var uids []int
	gms := 0
	for _, p := range samsungPkgs {
		u := m[p]
		if u <= 0 {
			continue
		}
		uids = append(uids, u)
		if p == gmsPkg {
			gms = u
		}
	}
	return gms, uids
}

func packageUids() map[string]int {
	out, err := run("/system/bin/cmd", "package", "list", "packages", "-U")
	if err != nil && out == "" {
		return nil
	}
	return parsePackageUids(out)
}

var (
	samsungOnce sync.Once
	samsungDev  bool
)

// isSamsung 只在三星机型上调用三星私有的联网管理事务。
func isSamsung() bool {
	samsungOnce.Do(func() {
		out, _ := run("/system/bin/getprop", "ro.product.manufacturer")
		if !strings.Contains(strings.ToLower(out), "samsung") {
			out, _ = run("/system/bin/getprop", "ro.product.brand")
		}
		samsungDev = strings.Contains(strings.ToLower(out), "samsung")
	})
	return samsungDev
}

// chargingFrom 读取 sysfs 的电池状态；Samsung 的 isCharging 只用于展示，这里近似即可。
func chargingFrom(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	s := strings.TrimSpace(string(b))
	return s == "Charging" || s == "Full"
}

// uidCanConnect 以指定 uid 身份连一个国内地址，判断该 uid 是否被防火墙拦截。
func uidCanConnect(uid int) bool {
	_, err := run("/system/bin/su", strconv.Itoa(uid), "-c",
		"/system/bin/toybox nc -w 3 -z "+probeAddr+" "+probePort)
	return err == nil
}

// selfCanConnect 用 root 身份探测同一个地址，用来排除「整机没网」而不是「GMS 被拦」。
func selfCanConnect() bool {
	_, err := run("/system/bin/toybox", "nc", "-w", "3", "-z", probeAddr, probePort)
	return err == nil
}

// samsungState 用包管理器和 sysfs 判断 GMS 是否被三星拦住，完全不碰 system_server 的
// AlarmManager 锁。网络本身不通时不判定为「三星拦截」。
func samsungState() SamsungGms {
	s := SamsungGms{Present: isSamsung(), Charging: chargingFrom(batteryStatus)}
	if !s.Present {
		s.GmsOK, s.SelfOK = true, true
		return s
	}
	s.GmsUid, s.Uids = uidsFrom(packageUids())
	if s.GmsUid == 0 {
		s.GmsOK, s.SelfOK = true, true
		return s
	}
	s.GmsOK = uidCanConnect(s.GmsUid)
	if s.GmsOK {
		s.SelfOK = true
	} else {
		s.SelfOK = selfCanConnect()
	}
	s.Limit = !s.GmsOK && s.SelfOK
	return s
}

// allowUid 以 system uid 调 binder，把 uid 的 Wi-Fi 和移动数据联网都放开。
func allowUid(uid int) error {
	for _, tx := range []int{txFirewallWifi, txFirewallMobile} {
		cmd := fmt.Sprintf("/system/bin/service call network_management %d i32 %d i32 1", tx, uid)
		out, err := run("/system/bin/su", "1000", "-c", cmd)
		if err != nil {
			return fmt.Errorf("tx %d: %v %s", tx, err, strings.TrimSpace(out))
		}
		// 成功返回 Result: Parcel(00000000 '....')（中间空白不定）；失败会带异常文本
		if !parcelOK.MatchString(out) {
			return fmt.Errorf("tx %d: %s", tx, firstLine(out))
		}
	}
	return nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// applySamsung 把探测结果写进状态文件，供 App 展示。
func (k *Keeper) applySamsung(sa SamsungGms) {
	k.st.SamsungPresent, k.st.SamsungLimit = sa.Present, sa.Limit
	k.st.SamsungCharging, k.st.SamsungGmsOK = sa.Charging, sa.GmsOK
	k.st.SamsungSelfOK = sa.SelfOK
}

// fixSamsung 发现 GMS 确实被拦时放开全部相关 uid；只有确认恢复后才计数，返回本轮状态。
func (k *Keeper) fixSamsung() SamsungGms {
	sa := samsungState()
	k.applySamsung(sa)
	if !sa.Limit || sa.GmsUid == 0 {
		return sa
	}
	var failed []string
	for _, u := range sa.Uids {
		if err := allowUid(u); err != nil {
			failed = append(failed, fmt.Sprintf("%d(%v)", u, err))
		}
	}
	sa.GmsOK = uidCanConnect(sa.GmsUid)
	k.st.SamsungGmsOK = sa.GmsOK
	if sa.GmsOK {
		sa.SelfOK = true
		k.st.SamsungSelfOK = true
		k.st.SamsungUnblocks++
		if k.hist != nil {
			k.hist.append(HistRec{K: "u", T: time.Now().Unix()})
		}
	}
	res := "已恢复"
	if !sa.GmsOK {
		res = "仍被拦"
	}
	k.log("三星限制了 GMS 联网（充电=%v），放开 uid %v → %s%s", sa.Charging, sa.Uids, res,
		map[bool]string{true: "，失败: " + strings.Join(failed, " "), false: ""}[len(failed) > 0])
	return sa
}
