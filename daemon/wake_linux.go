//go:build linux

package main

import (
	"encoding/binary"
	"os"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// WakeTimer 是能把设备从休眠中唤醒的一次性定时器（CLOCK_BOOTTIME_ALARM）；
// 普通 sleep 在 CPU 挂起时不计时，熄屏后会无限推迟。每轮检查后用 Reset 重新设定间隔，
// 这样免检测时段和退避才能动态改变唤醒节奏。
type WakeTimer struct {
	fd       int
	Wakeable bool
}

func newWakeTimer(d time.Duration) (*WakeTimer, error) {
	wakeable := true
	fd, err := unix.TimerfdCreate(unix.CLOCK_BOOTTIME_ALARM, unix.TFD_CLOEXEC)
	if err != nil {
		wakeable = false
		fd, err = unix.TimerfdCreate(unix.CLOCK_BOOTTIME, unix.TFD_CLOEXEC)
		if err != nil {
			return nil, err
		}
	}
	w := &WakeTimer{fd: fd, Wakeable: wakeable}
	if err := w.Reset(d); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return w, nil
}

// Reset 把定时器重新设为 d 之后一次性到期；d<=0 视为立即到期。
func (w *WakeTimer) Reset(d time.Duration) error {
	ts := unix.Timespec{Nsec: 1}
	if d > 0 {
		ts = unix.NsecToTimespec(int64(d))
	}
	return unix.TimerfdSettime(w.fd, 0, &unix.ItimerSpec{Value: ts}, nil)
}

// Wait 阻塞到下一次到期，返回期间到期的次数。
func (w *WakeTimer) Wait() (uint64, error) {
	buf := make([]byte, 8)
	for {
		_, err := unix.Read(w.fd, buf)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		return binary.LittleEndian.Uint64(buf), nil
	}
}

const wakeLockName = "fcm-keeper"

// acquireWakeLock 尝试持有内核 wakelock（超时自动释放），返回是否成功。
// sysfs 的超时单位是毫秒；部分内核不提供 CONFIG_PM_WAKELOCKS，此时要暴露出来，
// 便于解释熄屏检查被打断。
func acquireWakeLock(timeout time.Duration) bool {
	err := os.WriteFile("/sys/power/wake_lock",
		[]byte(wakeLockName+" "+strconv.FormatInt(timeout.Milliseconds(), 10)), 0)
	return err == nil
}

func releaseWakeLock() {
	_ = os.WriteFile("/sys/power/wake_unlock", []byte(wakeLockName), 0)
}

func bindMount(src, dst string) error {
	return unix.Mount(src, dst, "", unix.MS_BIND, "")
}
