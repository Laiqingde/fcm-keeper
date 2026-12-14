package main

import (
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

// nightPowerSave 逐个读取识别依据，判断系统是否处于夜间省电。
// 普通省电模式（low_power）不在此判定，keys 为空（未标定）时恒为 false。
func nightPowerSave(keys []NightKey) bool {
	for _, k := range keys {
		out, err := run("/system/bin/settings", "get", k.NS, k.Key)
		if err != nil {
			continue
		}
		if matchSetting(out, k.On) {
			return true
		}
	}
	return false
}

// powerSaveMode 读取普通省电模式状态，仅用于展示，不参与免检测判定。
func powerSaveMode() bool {
	out, err := run("/system/bin/settings", "get", "global", "low_power")
	return err == nil && matchSetting(out, "1")
}
