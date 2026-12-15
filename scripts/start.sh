#!/system/bin/sh
# 启动守护进程（通常由「FCM 监控」App 调用；手动：su -M -c sh /data/adb/fcm-keeper/start.sh）
# 二进制由 App 释放到 $BIN，本脚本不负责更新。
# -M 让守护进程运行在全局挂载命名空间（hosts bind mount 才能对所有 App 生效）。
D=/data/adb/fcm-keeper
BIN=$D/fcm-keeper-run
mkdir -p $D
[ -x "$BIN" ] || { echo "找不到 $BIN"; exit 1; }
if [ -f $D/supervisor.pid ] && kill -0 "$(cat $D/supervisor.pid)" 2>/dev/null; then
  echo "已在运行 supervisor=$(cat $D/supervisor.pid)"; exit 0
fi
setsid sh -c 'D=/data/adb/fcm-keeper
  echo $$ > $D/supervisor.pid
  # daemon.out 超过 1MB 时把最后 64KB 存到 .1，再原地清空：守护进程以追加方式写入，句柄不变
  (while kill -0 $$ 2>/dev/null; do
    sleep 300
    [ -f $D/daemon.out ] || continue
    [ "$(wc -c < $D/daemon.out)" -gt 1048576 ] || continue
    tail -c 65536 $D/daemon.out > $D/daemon.out.1 && : > $D/daemon.out
  done) &
  while true; do
    echo "$(date +%F_%T) supervisor start" >> $D/daemon.out
    $D/fcm-keeper-run daemon >> $D/daemon.out 2>&1
    sleep 10
  done' </dev/null >/dev/null 2>&1 &
sleep 2
echo "已启动 supervisor=$(cat $D/supervisor.pid 2>/dev/null) daemon=$(head -1 $D/lock 2>/dev/null)"
