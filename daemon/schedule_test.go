package main

import (
	"fmt"
	"testing"
	"time"
)

var testLoc = time.FixedZone("+0800", 8*3600)

func at(h, m int) time.Time { return time.Date(2026, 12, 14, h, m, 0, 0, testLoc) }

func TestParseHHMM(t *testing.T) {
	if m, ok := parseHHMM("23:00"); !ok || m != 23*60 {
		t.Fatalf("23:00 = %d %v", m, ok)
	}
	if m, ok := parseHHMM(" 7:05 "); !ok || m != 7*60+5 {
		t.Fatalf("7:05 = %d %v", m, ok)
	}
	for _, s := range []string{"", "23", "24:00", "23:60", "ab:cd", "23:00:00", "-1:00"} {
		if _, ok := parseHHMM(s); ok {
			t.Fatalf("%q 应判定为非法", s)
		}
	}
}

func TestInQuiet(t *testing.T) {
	start, end := 23*60, 7*60 // 跨零点
	cases := []struct {
		t    time.Time
		want bool
	}{
		{at(23, 0), true},
		{at(23, 30), true},
		{at(0, 0), true},
		{at(6, 59), true},
		{at(7, 0), false},
		{at(22, 59), false},
		{at(12, 0), false},
	}
	for _, c := range cases {
		if got := inQuiet(c.t, start, end); got != c.want {
			t.Fatalf("%s 跨零点判定 = %v want %v", c.t.Format("15:04"), got, c.want)
		}
	}
	if !inQuiet(at(10, 0), 9*60, 11*60) || inQuiet(at(12, 0), 9*60, 11*60) {
		t.Fatal("同日时段判定错误")
	}
	if inQuiet(at(23, 0), 23*60, 23*60) {
		t.Fatal("起止相等不应生效")
	}
}

func TestQuietRemaining(t *testing.T) {
	start, end := 23*60, 7*60
	if d := quietRemaining(at(23, 30), start, end); d != 7*time.Hour+30*time.Minute {
		t.Fatalf("23:30 剩余 %v", d)
	}
	if d := quietRemaining(at(6, 59), start, end); d != time.Minute {
		t.Fatalf("06:59 剩余 %v", d)
	}
	if d := quietRemaining(at(12, 0), start, end); d != 0 {
		t.Fatalf("不在时段内应返回 0，得到 %v", d)
	}
}

func TestBackoffInterval(t *testing.T) {
	base, max := 3*time.Minute, 60*time.Minute
	want := []time.Duration{3, 6, 12, 24, 48, 60, 60}
	for lvl, w := range want {
		if got := backoffInterval(base, max, lvl); got != w*time.Minute {
			t.Fatalf("level %d = %v want %v", lvl, got, w*time.Minute)
		}
	}
	if got := backoffInterval(base, max, -1); got != base {
		t.Fatalf("负 level 应返回 base，得到 %v", got)
	}
}

func TestNightWindow(t *testing.T) {
	if s, e, ok := nightWindow(0, 2, 7, 0); !ok || s != 2 || e != 7*60 {
		t.Fatalf("0:02–7:00 = %d %d %v", s, e, ok)
	}
	if s, e, ok := nightWindow(17, 0, 7, 3); !ok || s != 17*60 || e != 7*60+3 {
		t.Fatalf("跨零点窗口 = %d %d %v", s, e, ok)
	}
	for _, c := range [][4]int{{24, 0, 7, 0}, {0, 60, 7, 0}, {0, 0, 24, 0}, {0, 0, 7, 60}, {-1, 0, 7, 0}} {
		if _, _, ok := nightWindow(c[0], c[1], c[2], c[3]); ok {
			t.Fatalf("%v 越界应无效", c)
		}
	}
	if _, _, ok := nightWindow(0, 0, 0, 0); ok {
		t.Fatal("起止相等应无效")
	}
}

func TestParseOptStandbyPrefs(t *testing.T) {
	body := `<?xml version='1.0' encoding='utf-8' standalone='yes' ?>
<map>
    <boolean name="PREF_KEY_IN_SLEEP_STANDBY_OPTIMIZATION_PERIOD" value="%s" />
    <int name="PREF_KEY_SLEEP_STANDBY_OPTIMIZATION_MODE" value="1" />
</map>`
	if !parseOptStandbyPrefs([]byte(fmt.Sprintf(body, "true"))) {
		t.Fatal("true 应判定为生效")
	}
	if parseOptStandbyPrefs([]byte(fmt.Sprintf(body, "false"))) {
		t.Fatal("false 不应判定为生效")
	}
	if parseOptStandbyPrefs([]byte("<map></map>")) || parseOptStandbyPrefs([]byte("not xml")) {
		t.Fatal("缺少标志或非法 XML 不应判定为生效")
	}
}

func TestMatchSetting(t *testing.T) {
	if !matchSetting("1\n", "1") {
		t.Fatal("应命中")
	}
	for _, out := range []string{"null\n", "0", "", "1 0"} {
		if matchSetting(out, "1") {
			t.Fatalf("%q 不应命中", out)
		}
	}
}
