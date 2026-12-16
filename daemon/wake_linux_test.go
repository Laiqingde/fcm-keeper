//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestWakeTimerWatchFileChange(t *testing.T) {
	dir := t.TempDir()
	p, err := newPrefWatcher([]string{dir}, "opt_standby.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(p.fd)

	wt, err := newWakeTimer(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(wt.fd)
	wt.watch = p
	wt.watchOn = true

	type result struct {
		n   uint64
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := wt.Wait()
		done <- result{n, err}
	}()

	time.Sleep(100 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(dir, "other.xml"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		t.Fatalf("无关文件不应唤醒：n=%d err=%v", r.n, r.err)
	case <-time.After(150 * time.Millisecond):
	}

	if err := os.WriteFile(filepath.Join(dir, "opt_standby.xml"), []byte("<map/>"), 0644); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("等待出错: %v", r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("opt_standby.xml 变化未及时唤醒")
	}
}
