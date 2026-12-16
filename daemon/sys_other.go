//go:build !linux

package main

import (
	"errors"
	"time"
)

// 非 Linux 平台只用于本机跑单元测试。

type WakeTimer struct{ Wakeable bool }

func newWakeTimer(time.Duration) (*WakeTimer, error) {
	return nil, errors.New("仅支持 Linux/Android")
}
func (w *WakeTimer) Wait() (uint64, error)     { return 0, errors.New("仅支持 Linux/Android") }
func (w *WakeTimer) Reset(time.Duration) error { return errors.New("仅支持 Linux/Android") }
func (w *WakeTimer) WatchStandby(bool)         {}
func acquireWakeLock(time.Duration) bool       { return false }
func releaseWakeLock()                         {}
func bindMount(string, string) error           { return errors.New("仅支持 Linux/Android") }
