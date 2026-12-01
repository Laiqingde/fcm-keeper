#!/system/bin/sh
# 停止守护进程（先停外层循环，再停 daemon）。不删除放行规则，需要时另执行 fcm-keeper-run fw-clear。
D=/data/adb/fcm-keeper
[ -f $D/supervisor.pid ] && kill "$(cat $D/supervisor.pid)" 2>/dev/null
[ -f $D/lock ] && kill "$(head -1 $D/lock)" 2>/dev/null
rm -f $D/supervisor.pid
echo "已停止"
