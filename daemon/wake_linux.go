//go:build linux

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// WakeTimer 是能把设备从休眠中唤醒的一次性定时器（CLOCK_BOOTTIME_ALARM）；
// 普通 sleep 在 CPU 挂起时不计时，熄屏后会无限推迟。每轮检查后用 Reset 重新设定间隔，
// 这样免检测时段和退避才能动态改变唤醒节奏。
// 夜间省电免检测期间还会监听智能管理器的 opt_standby.xml，系统退出优化时立即醒来。
type WakeTimer struct {
	fd       int
	Wakeable bool
	watch    *prefWatcher
	watchOn  bool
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

// prefWatcher 用 inotify 监听目录中指定文件的变化。
type prefWatcher struct {
	fd    int
	names map[string]bool
}

func newPrefWatcher(dirs []string, names ...string) (*prefWatcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	watched := 0
	for _, dir := range dirs {
		// 只关心写入完成或原子替换完成，避免读到 SharedPreferences 写到一半的文件。
		if _, err := unix.InotifyAddWatch(fd, dir, unix.IN_CLOSE_WRITE|unix.IN_MOVED_TO); err == nil {
			watched++
		}
	}
	if watched == 0 {
		unix.Close(fd)
		return nil, errors.New("没有可监听的目录")
	}
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	return &prefWatcher{fd: fd, names: set}, nil
}

// drain 读取当前排队的所有 inotify 事件，返回其中是否有目标文件变化。
func (p *prefWatcher) drain() (bool, error) {
	buf := make([]byte, 4096)
	changed := false
	for {
		n, err := unix.Read(p.fd, buf)
		if err == unix.EINTR {
			continue
		}
		if errors.Is(err, unix.EAGAIN) {
			return changed, nil
		}
		if err != nil {
			return changed, err
		}
		if n <= 0 {
			return changed, nil
		}
		off := 0
		for off+16 <= n {
			wd := int32(binary.LittleEndian.Uint32(buf[off:]))
			mask := binary.LittleEndian.Uint32(buf[off+4:])
			length := int(binary.LittleEndian.Uint32(buf[off+12:]))
			off += 16
			if length < 0 || off+length > n {
				break
			}
			nameBytes := buf[off : off+length]
			if i := bytes.IndexByte(nameBytes, 0); i >= 0 {
				nameBytes = nameBytes[:i]
			}
			name := string(nameBytes)
			off += length
			if wd == -1 || mask&unix.IN_Q_OVERFLOW != 0 || p.names[name] {
				changed = true
			}
		}
	}
}

func (w *WakeTimer) waitTimer() (uint64, error) {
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

// WatchStandby 开启/关闭对睡眠待机优化偏好文件的监听；开启后文件变化会让 Wait 提前返回。
// 监听不可用时自动退回普通定时器。
func (w *WakeTimer) WatchStandby(enable bool) {
	if !enable {
		w.watchOn = false
		return
	}
	if w.watch == nil {
		dirs := make([]string, 0, len(smartManagerPkgs))
		for _, pkg := range smartManagerPkgs {
			dirs = append(dirs, "/data/user/0/"+pkg+"/shared_prefs")
		}
		p, err := newPrefWatcher(dirs, "opt_standby.xml")
		if err != nil {
			return
		}
		w.watch = p
	}
	w.watchOn = true
}

// Wait 阻塞到下一次到期，或（监听开启时）目标偏好文件发生变化；返回期间到期/变化次数。
func (w *WakeTimer) Wait() (uint64, error) {
	if !w.watchOn || w.watch == nil {
		return w.waitTimer()
	}
	for {
		fds := []unix.PollFd{
			{Fd: int32(w.fd), Events: unix.POLLIN},
			{Fd: int32(w.watch.fd), Events: unix.POLLIN},
		}
		n, err := unix.Poll(fds, -1)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		if fds[0].Revents&unix.POLLIN != 0 {
			return w.waitTimer()
		}
		if fds[1].Revents&unix.POLLIN != 0 {
			changed, err := w.watch.drain()
			if err != nil {
				w.watchOn = false
				return w.waitTimer()
			}
			if changed {
				// 系统退出优化写文件时可能没有其他 wakelock，临时持有几秒确保本轮能完成重判。
				acquireWakeLock(5 * time.Second)
				return 1, nil
			}
		}
		if fds[1].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			w.watchOn = false
			return w.waitTimer()
		}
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
