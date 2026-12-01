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
setsid sh -c 'echo $$ > /data/adb/fcm-keeper/supervisor.pid
  while true; do
    echo "$(date +%F_%T) supervisor start" >> /data/adb/fcm-keeper/daemon.out
    /data/adb/fcm-keeper/fcm-keeper-run daemon >> /data/adb/fcm-keeper/daemon.out 2>&1
    sleep 10
  done' </dev/null >/dev/null 2>&1 &
sleep 2
echo "已启动 supervisor=$(cat $D/supervisor.pid 2>/dev/null) daemon=$(head -1 $D/lock 2>/dev/null)"
