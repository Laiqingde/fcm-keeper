package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const sample = `SERVICE com.google.android.gms/.gcm.GcmService adf9a1a pid=17297 user=0
  Client:
    connected=mtalk.google.com/172.253.117.188,port=5228
    Is client connected: true
      In-use by client: GcmNetwork{100 Cell(0)}
    12-01 14:00:38.986 net=0: Sent Client HB; interval sent: 0
    12-01 14:00:39.179 net=0: Received Client HB Ack, interval received: 0
    12-01 14:06:02.482 net=0: Sent Client HB; interval sent: 0
    12-01 14:08:24.447 net=0: Close err:20 time:1455
    12-01 14:08:30.314 net=0: Connected
    12-01 14:08:30.383 net=0: Received org.telegram.messenger 0:1796105308852038%8eeb79b0f9fd7ecd
    12-01 14:08:55.738 net=0: No response to broadcast from com.android.chrome (id=0:1 time=3ms priority=NORMAL)
`

func TestParseGcm(t *testing.T) {
	loc := time.FixedZone("+0800", 8*3600)
	now := time.Date(2026, 12, 1, 14, 10, 0, 0, loc)
	g := parseGcm(sample, now, loc)
	if !g.Connected || g.Host != "mtalk.google.com" || g.IP != "172.253.117.188" || g.Port != 5228 {
		t.Fatalf("连接信息解析错误: %+v", g)
	}
	if g.VPN || g.InUse != "GcmNetwork{100 Cell(0)}" {
		t.Fatalf("网络解析错误: %q vpn=%v", g.InUse, g.VPN)
	}
	if len(g.Events) != 7 {
		t.Fatalf("事件数 %d", len(g.Events))
	}
	want := time.Date(2026, 12, 1, 14, 8, 30, 383e6, loc)
	if got := g.lastServerData(); !got.Equal(want) {
		t.Fatalf("lastServerData=%v want %v", got, want)
	}
	// 14:06:02 的心跳之后没有 Ack，只有 Close 和重连
	since := time.Date(2026, 12, 1, 14, 6, 2, 0, loc)
	if e, ok := g.findAfter(since, func(m string) bool { return strings.HasPrefix(m, "Received Client HB Ack") }); ok {
		t.Fatalf("不应找到 Ack: %+v", e)
	}
	if _, ok := g.findAfter(since, func(m string) bool { return strings.HasPrefix(m, "Sent Client HB") }); !ok {
		t.Fatal("应找到 Sent Client HB")
	}
}

func TestParseVPNAndYearWrap(t *testing.T) {
	loc := time.UTC
	now := time.Date(2027, 1, 1, 0, 5, 0, 0, loc)
	g := parseGcm("      In-use by client: GcmNetwork{323 VPN(17) [Cell(0)]}\n    12-31 23:59:58.000 net=17: Connected\n", now, loc)
	if !g.VPN {
		t.Fatal("应识别为 VPN")
	}
	if g.Events[0].T.Year() != 2026 {
		t.Fatalf("跨年年份错误: %v", g.Events[0].T)
	}
}

func TestRenderHosts(t *testing.T) {
	base := "127.0.0.1 localhost\n# >>> fcm-keeper old\n1.2.3.4 mtalk.google.com\n# <<< fcm-keeper\n"
	out := renderHosts(base, []string{"9.9.9.9", "8.8.8.8"})
	if strings.Contains(out, "1.2.3.4") || !strings.Contains(out, "9.9.9.9 mtalk.google.com") ||
		!strings.Contains(out, "8.8.8.8 mtalk4.google.com") || !strings.HasPrefix(out, "127.0.0.1 localhost\n") {
		t.Fatalf("渲染错误:\n%s", out)
	}
	if strings.Count(out, blockBegin) != 1 {
		t.Fatal("块重复")
	}
	cleared := renderHosts(out, nil)
	if cleared != "127.0.0.1 localhost\n" {
		t.Fatalf("清除错误: %q", cleared)
	}
}

func TestParsePackageUids(t *testing.T) {
	out := `package:com.google.android.gms uid:10282
package:com.android.chrome uid:10123
package:com.google.android.configupdater uid:10257
package:com.google.android.calendar
`
	m := parsePackageUids(out)
	gms, uids := uidsFrom(m)
	if gms != 10282 {
		t.Fatalf("gms uid=%d", gms)
	}
	want := []int{10282, 10257}
	if len(uids) != len(want) {
		t.Fatalf("uids=%v want %v", uids, want)
	}
	for i := range want {
		if uids[i] != want[i] {
			t.Fatalf("uids=%v want %v", uids, want)
		}
	}
	if gms, uids := uidsFrom(parsePackageUids("nothing")); gms != 0 || len(uids) != 0 {
		t.Fatal("无匹配时应为空")
	}
}

func TestChargingFrom(t *testing.T) {
	p := t.TempDir() + "/status"
	if err := os.WriteFile(p, []byte("Charging\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if !chargingFrom(p) {
		t.Fatal("Charging 应判定为充电")
	}
	os.WriteFile(p, []byte("Discharging"), 0644)
	if chargingFrom(p) {
		t.Fatal("Discharging 不应判定为充电")
	}
	if chargingFrom(t.TempDir() + "/missing") {
		t.Fatal("文件不存在时应为 false")
	}
}

func TestParcelOK(t *testing.T) {
	ok := "Result: Parcel(\t00000000    '....')\n"
	bad := "Result: Parcel(\n0x00000000: ffffffff 0000001c 006e004f 0079006c '........O.n.l.y.'\n"
	if !parcelOK.MatchString(ok) || parcelOK.MatchString(bad) {
		t.Fatal("Parcel 成功判定错误")
	}
}

func TestPushesFrom(t *testing.T) {
	loc := time.FixedZone("+0800", 8*3600)
	g := parseGcm(`    12-01 13:44:09.101 net=0: Received org.telegram.messenger 0:1796103802650750%8eeb79b0f9fd7ecd
    12-01 14:00:29.336 net=0: Received com.android.chrome 0:1796104829269180%0f493ae6f9fd7ecd
    12-01 14:00:29.362 net=0: Failed to broadcast to stopped app com.android.chrome (id=0:1796104829269180%0f493ae6f9fd7ecd time=7ms priority=NORMAL)
`, time.Date(2026, 12, 1, 15, 0, 0, 0, loc), loc)
	p := pushesFrom(g.Events, 10)
	if len(p) != 2 || p[0].Pkg != "org.telegram.messenger" || p[0].DelayS != 46.4 || p[0].Dropped {
		t.Fatalf("第一条错误: %+v", p)
	}
	if !p[1].Dropped || p[1].DelayS > 1 {
		t.Fatalf("第二条错误: %+v", p[1])
	}
}

func TestHistory(t *testing.T) {
	dir := t.TempDir()
	h := openHistory(dir)
	loc := time.Local
	now := time.Now()
	ts := now.Add(-10 * time.Minute).In(loc)
	line := func(tm time.Time, msg string) string {
		return "    " + tm.Format("01-02 15:04:05.000") + " net=0: " + msg + "\n"
	}
	us := ts.UnixMicro() - 2_000_000
	dump := "    Is client connected: true\n" +
		line(ts, "Received com.tencent.mm 0:"+strconv.FormatInt(us, 10)+"%abc") +
		line(ts.Add(time.Minute), "Close err:20 time:300")
	g := parseGcm(dump, now.In(loc), loc)
	h.record(g, SamsungGms{Limit: true}, true)
	h.record(g, SamsungGms{Limit: true}, true) // 第二次不应重复记录推送和断开
	s := h.snapshot(24 * time.Hour)
	if len(s.Samples) != 2 || len(s.Pushes) != 1 || len(s.Closes) != 1 {
		t.Fatalf("samples=%d pushes=%d closes=%d", len(s.Samples), len(s.Pushes), len(s.Closes))
	}
	if s.Pushes[0][1] != "com.tencent.mm" || s.Pushes[0][2].(float64) < 1.9 {
		t.Fatalf("推送记录错误: %v", s.Pushes[0])
	}
	if s.Samples[0][1] != 1 || s.Samples[0][3] != 1 {
		t.Fatalf("采样错误: %v", s.Samples[0])
	}
	// 重新打开后去重状态仍然有效
	h2 := openHistory(dir)
	h2.record(g, SamsungGms{}, true)
	if n := len(h2.snapshot(24 * time.Hour).Pushes); n != 1 {
		t.Fatalf("重开后重复记录: %d", n)
	}
	if ps := h2.pushes(24*time.Hour, 10); len(ps) != 1 || ps[0].Pkg != "com.tencent.mm" || ps[0].T != ts.Unix() {
		t.Fatalf("轻量推送记录错误: %+v", ps)
	}
	if n := len(h2.pushes(5*time.Minute, 10)); n != 0 {
		t.Fatalf("时间窗口过滤失效: %d", n)
	}
}
