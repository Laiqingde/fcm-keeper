package com.gao.fcmmonitor

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action == Intent.ACTION_BOOT_COMPLETED) {
            // 重启后清掉「用户手动停止」标记，等取得 root 后自动拉起守护进程
            context.getSharedPreferences(MonitorService.PREFS, Context.MODE_PRIVATE)
                .edit().putBoolean(MonitorService.KEY_USER_STOPPED, false).apply()
            MonitorService.ensureRunning(context)
        }
    }
}
