package main

import (
	"encoding/json"
	"os"
)

// NightKey 描述一个代表「夜间省电」的系统设置项：命名空间 + 键 + 命中值。
// 三星没有公开这个功能的键名，标定后填入 builtInNightKeys，也可用 config.json 覆盖。
type NightKey struct {
	NS  string `json:"ns"`
	Key string `json:"key"`
	On  string `json:"on"`
}

// builtInNightKeys 是标定后填入的默认识别依据；为空表示尚未标定，自动识别不可用。
// 三星「智能管理器 → 电池优化 → 睡眠待机优化」：优化真正生效时为 1。设备静止一段时间后才置位，
// 时段内亮屏解锁会临时解除，窗口结束后也要等亮屏才清零，所以它反映的是「此刻是否在省电」而非时间窗口。
var builtInNightKeys = []NightKey{{NS: "secure", Key: "restart_nap_after_start", On: "1"}}

const (
	defaultQuietStart  = "23:00"
	defaultQuietEnd    = "07:00"
	defaultBackoffMax  = 60
	defaultIdlePollMin = 30
)

// FileConfig 是 App 写到 Dir/config.json 的设置，App 总是写全量。
type FileConfig struct {
	V                int        `json:"v"`
	QuietEnabled     bool       `json:"quiet_enabled"`
	QuietStart       string     `json:"quiet_start"`
	QuietEnd         string     `json:"quiet_end"`
	NightAutoEnabled bool       `json:"night_auto_enabled"`
	NightKeys        []NightKey `json:"night_keys"`
	BackoffEnabled   bool       `json:"backoff_enabled"`
	BackoffMaxMin    int        `json:"backoff_max_min"`
	IdlePollMin      int        `json:"idle_poll_min"`
}

func defaultFileConfig() FileConfig {
	return FileConfig{
		V:              1,
		QuietStart:     defaultQuietStart,
		QuietEnd:       defaultQuietEnd,
		BackoffEnabled: true,
		BackoffMaxMin:  defaultBackoffMax,
		IdlePollMin:    defaultIdlePollMin,
	}
}

func validNS(ns string) bool { return ns == "global" || ns == "secure" || ns == "system" }

// normalize 校验并补全配置，非法的单项回退默认值。
func (c FileConfig) normalize() FileConfig {
	def := defaultFileConfig()
	out := c
	out.V = 1
	if _, ok := parseHHMM(c.QuietStart); !ok {
		out.QuietStart = def.QuietStart
	}
	if _, ok := parseHHMM(c.QuietEnd); !ok {
		out.QuietEnd = def.QuietEnd
	}
	if c.BackoffMaxMin < 1 || c.BackoffMaxMin > 720 {
		out.BackoffMaxMin = def.BackoffMaxMin
	}
	if c.IdlePollMin < 1 || c.IdlePollMin > 180 {
		out.IdlePollMin = def.IdlePollMin
	}
	var keys []NightKey
	for _, k := range c.NightKeys {
		if validNS(k.NS) && k.Key != "" && k.On != "" {
			keys = append(keys, k)
		}
	}
	out.NightKeys = keys
	return out
}

// loadFileConfig 读取 Dir/config.json；第二个返回值表示是否成功读到有效配置。
func loadFileConfig(dir string) (FileConfig, bool) {
	b, err := os.ReadFile(dir + "/config.json")
	if err != nil {
		return defaultFileConfig(), false
	}
	var c FileConfig
	if err := json.Unmarshal(b, &c); err != nil || c.V != 1 {
		return defaultFileConfig(), false
	}
	return c.normalize(), true
}

// nightKeys 返回当前生效的夜间省电识别依据，config.json 优先于内置列表。
func (c FileConfig) nightKeys() []NightKey {
	if len(c.NightKeys) > 0 {
		return c.NightKeys
	}
	return builtInNightKeys
}

// quietMinutes 返回免检测时段的起止分钟数，以及时间是否合法。
func (c FileConfig) quietMinutes() (int, int, bool) {
	s, ok1 := parseHHMM(c.QuietStart)
	e, ok2 := parseHHMM(c.QuietEnd)
	return s, e, ok1 && ok2
}
