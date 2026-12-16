package main

import (
	"encoding/xml"
	"os"
	"strconv"
	"strings"
	"time"
)

// parseHHMM 解析 "HH:MM"，返回当天分钟数。
func parseHHMM(s string) (int, bool) {
	f := strings.Split(strings.TrimSpace(s), ":")
	if len(f) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(f[0])
	m, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func minutesOf(t time.Time) int { return t.Hour()*60 + t.Minute() }

// inQuiet 判断 now 是否落在 [start,end) 内；start>end 表示跨零点，起止相等视为不生效。
func inQuiet(now time.Time, start, end int) bool {
	if start == end {
		return false
	}
	m := minutesOf(now)
	if start < end {
		return m >= start && m < end
	}
	return m >= start || m < end
}

// quietRemaining 返回到时段结束的时长（不在时段内返回 0），最少 1 分钟。
func quietRemaining(now time.Time, start, end int) time.Duration {
	if !inQuiet(now, start, end) {
		return 0
	}
	m := minutesOf(now)
	var rem int
	switch {
	case start < end:
		rem = end - m
	case m >= start:
		rem = 24*60 - m + end
	default:
		rem = end - m
	}
	d := time.Duration(rem)*time.Minute - time.Duration(now.Second())*time.Second
	if d < time.Minute {
		d = time.Minute
	}
	return d
}

// backoffInterval 按 level 逐级翻倍，封顶 max。
func backoffInterval(base, max time.Duration, level int) time.Duration {
	if level <= 0 {
		return base
	}
	d := base
	for i := 0; i < level; i++ {
		d *= 2
		if d >= max {
			return max
		}
	}
	return d
}

// matchSetting 判断 `settings get` 的输出是否等于命中值；键不存在时输出 "null"。
func matchSetting(out, on string) bool { return strings.TrimSpace(out) == on }

// settingMatches 读取一个设置项，判断它是否等于命中值。
func settingMatches(k NightKey) bool {
	out, err := run("/system/bin/settings", "get", k.NS, k.Key)
	return err == nil && matchSetting(out, k.On)
}

func anySettingMatches(keys []NightKey) bool {
	for _, k := range keys {
		if settingMatches(k) {
			return true
		}
	}
	return false
}

// opt_standby.xml 中记录睡眠待机优化是否处于生效周期的键。
const sleepStandbyPrefKey = "PREF_KEY_IN_SLEEP_STANDBY_OPTIMIZATION_PERIOD"

// smartManagerPkgs 是三星「智能管理器」的包名（国行 / 国际版），opt_standby.xml 位于其私有目录。
var smartManagerPkgs = []string{"com.samsung.android.sm_cn", "com.samsung.android.sm"}

// parseOptStandbyPrefs 解析 opt_standby.xml，判断睡眠待机优化是否已开启生效。
func parseOptStandbyPrefs(b []byte) bool {
	var doc struct {
		Bools []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:"value,attr"`
		} `xml:"boolean"`
	}
	if xml.Unmarshal(b, &doc) != nil {
		return false
	}
	for _, it := range doc.Bools {
		if it.Name == sleepStandbyPrefKey && it.Value == "true" {
			return true
		}
	}
	return false
}

// samsungSleepStandbyActive 判断三星睡眠待机优化是否处于实际生效状态。
// 该标志只在三星启动优化动作（要求处于 ibs_* 窗口内且未充电）时置 true，结束恢复时清 false。
func samsungSleepStandbyActive() bool {
	for _, pkg := range smartManagerPkgs {
		b, err := os.ReadFile("/data/user/0/" + pkg + "/shared_prefs/opt_standby.xml")
		if err != nil {
			continue
		}
		if parseOptStandbyPrefs(b) {
			return true
		}
	}
	return false
}

// nightPowerSave 判断系统是否处于夜间省电。普通省电模式（low_power）不在此判定。
// override 是 config.json 的 night_keys：非空时按「任一命中」判定，完全取代内置规则。
// 否则读取三星睡眠待机优化的实际生效标志，并用 ibs_* 时间窗口兜底，防止进程被杀等残留状态。
func nightPowerSave(override []NightKey, now time.Time) bool {
	if len(override) > 0 {
		return anySettingMatches(override)
	}
	if !samsungSleepStandbyActive() {
		return false
	}
	s, e, ok := samsungNightWindow()
	return ok && inQuiet(now, s, e)
}

// samsungNightWindow 读取三星睡眠待机优化的生效窗口（settings global 的 ibs_*，含随机偏移后的实际分钟）。
func samsungNightWindow() (start, end int, ok bool) {
	if !settingMatches(NightKey{NS: "global", Key: "ibs_switch", On: "1"}) {
		return 0, 0, false
	}
	get := func(key string) (int, bool) {
		out, err := run("/system/bin/settings", "get", "global", key)
		if err != nil {
			return 0, false
		}
		n, err := strconv.Atoi(strings.TrimSpace(out))
		return n, err == nil
	}
	sh, ok1 := get("ibs_start_hour")
	sm, ok2 := get("ibs_start_minute")
	eh, ok3 := get("ibs_end_hour")
	em, ok4 := get("ibs_end_minute")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return 0, 0, false
	}
	return nightWindow(sh, sm, eh, em)
}

// nightWindow 把窗口的时分换算成分钟数；数值越界或起止相等（等于不生效）时返回 ok=false。
func nightWindow(sh, sm, eh, em int) (start, end int, ok bool) {
	if sh < 0 || sh > 23 || eh < 0 || eh > 23 || sm < 0 || sm > 59 || em < 0 || em > 59 {
		return 0, 0, false
	}
	start, end = sh*60+sm, eh*60+em
	return start, end, start != end
}

// powerSaveMode 读取普通省电模式状态，仅用于展示，不参与免检测判定。
func powerSaveMode() bool {
	out, err := run("/system/bin/settings", "get", "global", "low_power")
	return err == nil && matchSetting(out, "1")
}
