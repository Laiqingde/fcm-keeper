package com.gao.fcmmonitor

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import android.os.PowerManager
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull

/** 常驻通知 + 自动启动：取得 root 后发现守护进程没运行就拉起它。保活本身由守护进程负责。 */
class MonitorService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private var installedThisRun = false
    private val screenEvents = Channel<Unit>(Channel.CONFLATED)
    private val screenReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            screenEvents.trySend(Unit)
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        val filter = IntentFilter().apply {
            addAction(Intent.ACTION_SCREEN_ON)
            addAction(Intent.ACTION_SCREEN_OFF)
        }
        if (Build.VERSION.SDK_INT >= 33) {
            registerReceiver(screenReceiver, filter, Context.RECEIVER_NOT_EXPORTED)
        } else {
            registerReceiver(screenReceiver, filter)
        }
        val nm = getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(
            NotificationChannel(CHANNEL, "FCM 状态", NotificationManager.IMPORTANCE_LOW)
        )
        val first = build(Summary(Level.WARN, "FCM 监控", "正在读取状态…"))
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(NOTIF_ID, first, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(NOTIF_ID, first)
        }
        scope.launch { loop(nm) }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int = START_STICKY

    override fun onDestroy() {
        unregisterReceiver(screenReceiver)
        scope.cancel()
        super.onDestroy()
    }

    private suspend fun loop(nm: NotificationManager) {
        val pm = getSystemService(PowerManager::class.java)
        val prefs = getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        while (scope.isActive) {
            // 熄屏时不查询也不定时唤醒：等待亮屏/熄屏广播
            if (!pm.isInteractive) {
                screenEvents.receive()
                continue
            }
            var (snap, err) = Keeper.snapshotLight()
            val auto = prefs.getBoolean(KEY_AUTOSTART, true)
            val stoppedByUser = prefs.getBoolean(KEY_USER_STOPPED, false)
            // 首次拿到 root 时无条件走一次安装：内置版本与运行版本不同会自动替换（App 升级即守护程序升级）
            val needInstall = !installedThisRun || snap?.optBoolean("daemon_running") != true
            if (auto && !stoppedByUser && needInstall && Keeper.hasRoot()) {
                installedThisRun = true
                Keeper.start(this@MonitorService)
                delay(3000)
                Keeper.snapshotLight().let { snap = it.first; err = it.second }
            }
            nm.notify(NOTIF_ID, build(summarize(snap, err)))
            // 亮屏期间每分钟刷新一次；熄屏事件会提前结束等待
            withTimeoutOrNull(60_000) { screenEvents.receive() }
        }
    }

    private fun build(s: Summary): Notification {
        val color = when (s.level) {
            Level.OK -> 0xFF2E7D32.toInt()
            Level.WARN -> 0xFFF9A825.toInt()
            Level.BAD -> 0xFFC62828.toInt()
        }
        val open = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE
        )
        return Notification.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.ic_stat_fcm)
            .setColor(color)
            .setContentTitle(s.title)
            .setContentText(s.detail)
            .setContentIntent(open)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .build()
    }

    companion object {
        const val CHANNEL = "fcm_status"
        const val NOTIF_ID = 1
        const val PREFS = "fcm_monitor"
        const val KEY_AUTOSTART = "autostart"
        const val KEY_USER_STOPPED = "user_stopped"
        const val KEY_QUIET_ENABLED = "quiet_enabled"
        const val KEY_QUIET_START = "quiet_start"
        const val KEY_QUIET_END = "quiet_end"
        const val KEY_NIGHT_AUTO = "night_auto_enabled"
        const val KEY_BACKOFF = "backoff_enabled"

        fun ensureRunning(ctx: Context) {
            ctx.startForegroundService(Intent(ctx, MonitorService::class.java))
        }
    }
}
