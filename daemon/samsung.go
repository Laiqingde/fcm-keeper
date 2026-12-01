package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 三星国行 GmsAlarmManager 在「未充电 + 访问不了 www.google.com」时，通过
// NetworkManagementService.setFirewallRuleWifi/MobileData(uid, false) 切断 GMS、
// 配置更新、日历同步的联网。这里以 system uid 调同一个 binder 接口把它们放开，
// 不伪造充电状态，也不影响其他 App。

const (
	txFirewallWifi   = 91 // INetworkManagementService.setFirewallRuleWifi
	txFirewallMobile = 92 // INetworkManagementService.setFirewallRuleMobileData
	probeAddr        = "223.5.5.5"
	probePort        = "443"
)

type SamsungGms struct {
	Present  bool
	Limit    bool
	Charging bool
	GmsUid   int
	Uids     []int
}

var (
	parcelOK = regexp.MustCompile(`Parcel\(\s*00000000\s+'\.\.\.\.'\s*\)`)
	gaBoolRe = regexp.MustCompile(`^\s*(isGmsNetWorkLimt|isCharging):(true|false)`)
	gaUidRe  = regexp.MustCompile(`^\s*(mGmsPkgUid|mConfigupdaterUid|mGoogleCalendarUid|MultiUidList):\s*(\d+)`)
)

// parseGmsAlarm 解析 dumpsys alarm 中的 <GmsAlarmManager> 段。
func parseGmsAlarm(out string) SamsungGms {
	var s SamsungGms
	in := false
	seen := map[int]bool{}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "<GmsAlarmManager>") {
			in, s.Present = true, true
			continue
		}
		if !in {
			continue
		}
		if m := gaBoolRe.FindStringSubmatch(line); m != nil {
			v := m[2] == "true"
			if m[1] == "isGmsNetWorkLimt" {
				s.Limit = v
			} else {
				s.Charging = v
			}
			continue
		}
		if m := gaUidRe.FindStringSubmatch(line); m != nil {
			uid, _ := strconv.Atoi(m[2])
			if uid <= 0 || seen[uid] {
				continue
			}
			seen[uid] = true
			s.Uids = append(s.Uids, uid)
			if m[1] == "mGmsPkgUid" {
				s.GmsUid = uid
			}
			continue
		}
		// 段落结束：遇到下一个 <xxx> 段
		if strings.Contains(line, "<") && strings.Contains(line, ">") {
			break
		}
	}
	return s
}

func (sh *Shell) samsungGms() (SamsungGms, error) {
	out, err := run("/system/bin/dumpsys", "alarm")
	if err != nil && out == "" {
		return SamsungGms{}, fmt.Errorf("dumpsys alarm: %v", err)
	}
	return parseGmsAlarm(out), nil
}

// uidCanConnect 以指定 uid 身份连一个国内地址，判断该 uid 是否被防火墙拦截。
func uidCanConnect(uid int) bool {
	_, err := run("/system/bin/su", strconv.Itoa(uid), "-c",
		"/system/bin/toybox nc -w 3 -z "+probeAddr+" "+probePort)
	return err == nil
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

// fixSamsung 三星处于限制态且 GMS 确实被拦时，放开全部相关 uid。返回是否做了修复。
func (k *Keeper) fixSamsung() bool {
	sa, err := k.sh.samsungGms()
	if err != nil || !sa.Present {
		return false
	}
	k.st.SamsungLimit, k.st.SamsungCharging = sa.Limit, sa.Charging
	if !sa.Limit || sa.GmsUid == 0 {
		return false
	}
	if uidCanConnect(sa.GmsUid) {
		return false
	}
	var failed []string
	for _, u := range sa.Uids {
		if err := allowUid(u); err != nil {
			failed = append(failed, fmt.Sprintf("%d(%v)", u, err))
		}
	}
	ok := uidCanConnect(sa.GmsUid)
	k.st.SamsungUnblocks++
	if k.hist != nil {
		k.hist.append(HistRec{K: "u", T: time.Now().Unix()})
	}
	res := "已恢复"
	if !ok {
		res = "仍被拦"
	}
	k.log("三星限制了 GMS 联网（充电=%v），放开 uid %v → %s%s", sa.Charging, sa.Uids, res,
		map[bool]string{true: "，失败: " + strings.Join(failed, " "), false: ""}[len(failed) > 0])
	return true
}
