package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeCfg(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadFileConfigValid(t *testing.T) {
	dir := t.TempDir()
	writeCfg(t, dir, `{"v":1,"quiet_enabled":true,"quiet_start":"22:30","quiet_end":"06:30",
		"night_auto_enabled":true,"night_keys":[{"ns":"global","key":"sem_night","on":"1"}],
		"backoff_enabled":false,"backoff_max_min":30,"idle_poll_min":15}`)
	c, ok := loadFileConfig(dir)
	if !ok {
		t.Fatal("应读到有效配置")
	}
	if !c.QuietEnabled || c.QuietStart != "22:30" || c.QuietEnd != "06:30" || !c.NightAutoEnabled {
		t.Fatalf("时段配置错误: %+v", c)
	}
	if c.BackoffEnabled || c.BackoffMaxMin != 30 || c.IdlePollMin != 15 {
		t.Fatalf("退避配置错误: %+v", c)
	}
	keys := c.nightKeys()
	if len(keys) != 1 || keys[0].NS != "global" || keys[0].Key != "sem_night" || keys[0].On != "1" {
		t.Fatalf("夜间省电识别依据错误: %+v", keys)
	}
	if s, e, ok := c.quietMinutes(); !ok || s != 22*60+30 || e != 6*60+30 {
		t.Fatalf("时段解析错误: %d %d %v", s, e, ok)
	}
}

func TestLoadFileConfigFallback(t *testing.T) {
	def := defaultFileConfig()
	if c, ok := loadFileConfig(t.TempDir()); ok || !reflect.DeepEqual(c, def) {
		t.Fatal("文件缺失应回退默认")
	}
	dir := t.TempDir()
	for _, body := range []string{`{`, `{"v":2}`} {
		writeCfg(t, dir, body)
		if c, ok := loadFileConfig(dir); ok || !reflect.DeepEqual(c, def) {
			t.Fatalf("%s 应回退默认", body)
		}
	}
	// 合法 JSON 但单项非法：配置有效，非法项回退默认
	writeCfg(t, dir, `{"v":1,"quiet_start":"25:00","quiet_end":"0700","backoff_max_min":0,"idle_poll_min":-1}`)
	c, ok := loadFileConfig(dir)
	if !ok {
		t.Fatal("应视为有效配置")
	}
	if c.QuietStart != def.QuietStart || c.QuietEnd != def.QuietEnd ||
		c.BackoffMaxMin != def.BackoffMaxMin || c.IdlePollMin != def.IdlePollMin {
		t.Fatalf("非法项未回退默认: %+v", c)
	}
}

func TestNightKeys(t *testing.T) {
	// 未配置时用内置列表（标定前为空）
	if got := len(FileConfig{}.nightKeys()); got != len(builtInNightKeys) {
		t.Fatalf("应回退内置列表，得到 %d 项", got)
	}
	c := FileConfig{NightKeys: []NightKey{
		{NS: "bad", Key: "k", On: "1"},
		{NS: "global", Key: "", On: "1"},
		{NS: "secure", Key: "k", On: ""},
		{NS: "system", Key: "sem_night", On: "1"},
	}}.normalize()
	if len(c.NightKeys) != 1 || c.NightKeys[0].NS != "system" {
		t.Fatalf("非法识别依据未被过滤: %+v", c.NightKeys)
	}
}
