package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"time"
)

// 历史记录：GMS 自己只保留约 2 小时的事件，图表需要 24 小时，所以每轮检查落盘一次。
// 文件是 JSON Lines，每行一条，k 表示类型：
//   s 采样   {t, c 已连接, v 走 VPN, l 三星限制中, g GMS 能联网}
//   p 推送   {t, i 消息 id, p 包名, d 延迟秒, x 被丢弃}
//   c 断开   {t, m 原始日志}
//   u 自动放开三星拦截 {t}
// 只保留最近 48 小时，每小时裁剪一次。

const histKeep = 48 * time.Hour

type HistRec struct {
	K string  `json:"k"`
	T int64   `json:"t"`
	C bool    `json:"c,omitempty"`
	V bool    `json:"v,omitempty"`
	L bool    `json:"l,omitempty"`
	G bool    `json:"g,omitempty"`
	I string  `json:"i,omitempty"`
	P string  `json:"p,omitempty"`
	D float64 `json:"d,omitempty"`
	X bool    `json:"x,omitempty"`
	M string  `json:"m,omitempty"`
}

type History struct {
	path      string
	seen      map[string]bool // 已记录的推送 id 和断开事件，用于去重
	lastPrune time.Time
}

func openHistory(dir string) *History {
	h := &History{path: dir + "/history.jsonl", seen: map[string]bool{}}
	cut := time.Now().Add(-3 * time.Hour).Unix()
	for _, r := range h.read(cut) {
		if k := h.key(r); k != "" {
			h.seen[k] = true
		}
	}
	return h
}

func (h *History) key(r HistRec) string {
	switch r.K {
	case "p":
		return "p" + r.I
	case "c":
		return "c" + time.Unix(r.T, 0).Format("150405") + r.M
	}
	return ""
}

// read 返回 t >= since 的全部记录。
func (h *History) read(since int64) []HistRec {
	f, err := os.Open(h.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []HistRec
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		var r HistRec
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.T >= since {
			out = append(out, r)
		}
	}
	return out
}

func (h *History) append(recs ...HistRec) {
	if len(recs) == 0 {
		return
	}
	f, err := os.OpenFile(h.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	for _, r := range recs {
		b, _ := json.Marshal(r)
		w.Write(b)
		w.WriteByte('\n')
	}
	w.Flush()
}

func (h *History) prune() {
	if time.Since(h.lastPrune) < time.Hour {
		return
	}
	h.lastPrune = time.Now()
	keep := h.read(time.Now().Add(-histKeep).Unix())
	tmp := h.path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, r := range keep {
		b, _ := json.Marshal(r)
		w.Write(b)
		w.WriteByte('\n')
	}
	w.Flush()
	f.Close()
	os.Rename(tmp, h.path)
}

// record 写入一次采样，以及 GMS 事件里尚未记录过的推送和断开。
func (h *History) record(g GcmState, sa SamsungGms, gmsOK bool) {
	now := time.Now().Unix()
	recs := []HistRec{{K: "s", T: now, C: g.Connected, V: g.VPN, L: sa.Limit, G: gmsOK}}
	for _, p := range pushesFrom(g.Events, 1000) {
		r := HistRec{K: "p", T: p.T, I: p.ID, P: p.Pkg, D: p.DelayS, X: p.Dropped}
		if k := h.key(r); !h.seen[k] {
			h.seen[k] = true
			recs = append(recs, r)
		}
	}
	for _, e := range g.Events {
		if !strings.HasPrefix(e.Msg, "Close ") {
			continue
		}
		r := HistRec{K: "c", T: e.T.Unix(), M: e.Msg}
		if k := h.key(r); !h.seen[k] {
			h.seen[k] = true
			recs = append(recs, r)
		}
	}
	h.append(recs...)
	h.prune()
}

// SnapHistory 是给 App 画图用的紧凑格式。
type SnapHistory struct {
	Since    int64      `json:"since"`
	Samples  [][5]int64 `json:"samples"`  // [t, 已连接, 走VPN, 三星限制, GMS能联网]
	Pushes   [][]any    `json:"pushes"`   // [t, 包名, 延迟秒, 被丢弃]
	Closes   []int64    `json:"closes"`   // 断开时间
	Unblocks []int64    `json:"unblocks"` // 自动放开时间
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// pushes 只读取推送记录并限制条数，轻量快照无需构造 samples/closes 等数组。
func (h *History) pushes(window time.Duration, max int) []SnapPush {
	since := time.Now().Add(-window).Unix()
	f, err := os.Open(h.path)
	if err != nil {
		return []SnapPush{}
	}
	defer f.Close()
	var out []SnapPush
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		b := sc.Bytes()
		if !bytes.Contains(b, []byte(`"k":"p"`)) {
			continue
		}
		var r HistRec
		if json.Unmarshal(b, &r) != nil || r.K != "p" || r.T < since {
			continue
		}
		out = append(out, SnapPush{ID: r.I, T: r.T, Pkg: r.P, DelayS: r.D, Dropped: r.X})
	}
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

func (h *History) snapshot(window time.Duration) SnapHistory {
	since := time.Now().Add(-window).Unix()
	s := SnapHistory{Since: since, Samples: [][5]int64{}, Pushes: [][]any{}, Closes: []int64{}, Unblocks: []int64{}}
	for _, r := range h.read(since) {
		switch r.K {
		case "s":
			s.Samples = append(s.Samples, [5]int64{r.T, b2i(r.C), b2i(r.V), b2i(r.L), b2i(r.G)})
		case "p":
			s.Pushes = append(s.Pushes, []any{r.T, r.P, r.D, r.X})
		case "c":
			s.Closes = append(s.Closes, r.T)
		case "u":
			s.Unblocks = append(s.Unblocks, r.T)
		}
	}
	return s
}
