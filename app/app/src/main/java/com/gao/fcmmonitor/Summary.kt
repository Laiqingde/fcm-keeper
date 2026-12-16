package com.gao.fcmmonitor

import org.json.JSONObject

enum class Level { OK, WARN, BAD }

data class Summary(val level: Level, val title: String, val detail: String)

/** 快照里的 status 对象中与检测节奏相关的字段；全部带默认值，缺字段不报错。 */
data class Status(
    val quiet: Boolean = false,
    val quietReason: String = "",
    val quietUntil: String = "",
    val nightCalibrated: Boolean = false,
    val powerSave: Boolean = false,
    val backoffLevel: Int = 0,
    val restricted: Boolean = false,
    val probe: Boolean = false,
    val intervalMin: Int = 0,
    val samsungSelfCanConnect: Boolean = false,
) {
    companion object {
        fun of(o: JSONObject?): Status = if (o == null) Status() else Status(
            quiet = o.optBoolean("quiet"),
            quietReason = o.optString("quiet_reason"),
            quietUntil = o.optString("quiet_until"),
            nightCalibrated = o.optBoolean("night_calibrated"),
            powerSave = o.optBoolean("power_save"),
            backoffLevel = o.optInt("backoff_level"),
            restricted = o.optBoolean("restricted"),
            probe = o.optBoolean("probe"),
            intervalMin = o.optInt("interval_min"),
            samsungSelfCanConnect = o.optBoolean("samsung_self_can_connect"),
        )
    }
}

fun dur(sec: Long): String = when {
    sec < 0 -> "-"
    sec < 60 -> "${sec}秒"
    sec < 3600 -> "${sec / 60}分"
    else -> "${sec / 3600}小时${(sec % 3600) / 60}分"
}

/** 把快照归纳成一句话状态：红 = 没连上或守护进程没运行，黄 = 有延迟或三星拦截未解除。 */
fun summarize(s: JSONObject?, err: String): Summary {
    if (s == null) return Summary(Level.BAD, "无法读取状态", err)
    val now = s.optLong("time")
    val g = s.optJSONObject("gcm") ?: JSONObject()
    val sam = s.optJSONObject("samsung") ?: JSONObject()
    val pushes = s.optJSONArray("pushes")
    val st = Status.of(s.optJSONObject("status"))
    val connFor = if (g.optLong("connected_at") > 0) dur(now - g.optLong("connected_at")) else "-"
    val route = if (g.optBoolean("vpn")) "代理" else "直连"
    var maxRecent = 0.0
    if (pushes != null) for (i in maxOf(0, pushes.length() - 5) until pushes.length()) {
        val p = pushes.getJSONObject(i)
        if (now - p.optLong("t") < 1800) maxRecent = maxOf(maxRecent, p.optDouble("delay_s"))
    }
    return when {
        // 免检测和受限期间守护程序本来就不做完整检查，未连接不算故障
        st.quiet -> Summary(Level.WARN, "免检测时段", when {
            st.quietReason == "night-power-save" -> "夜间省电中，暂不检测"
            st.quietUntil.isNotEmpty() -> "免检测至 ${st.quietUntil}"
            else -> "手动时段内，暂不检测"
        })
        st.restricted -> Summary(Level.WARN, "联网受限 · 轻量探测中",
            "退避等级 ${st.backoffLevel} · 当前间隔 ${st.intervalMin} 分钟")
        !g.optBoolean("connected") -> Summary(Level.BAD, "FCM 未连接", g.optString("error", "正在重连"))
        !s.optBoolean("daemon_running") -> Summary(Level.BAD, "守护进程未运行", "FCM 已连接（$route），但没有保活")
        sam.optBoolean("limit") && !sam.optBoolean("gms_can_connect") && !g.optBoolean("vpn") ->
            Summary(Level.WARN, "三星拦截中", "等待下一轮自动放开 · 已连 $connFor")
        maxRecent > 60 -> Summary(Level.WARN, "推送有延迟", "最近最长 ${maxRecent.toInt()} 秒 · 已连 $connFor")
        else -> Summary(Level.OK, "FCM 正常", "$route · 已连 $connFor")
    }
}
