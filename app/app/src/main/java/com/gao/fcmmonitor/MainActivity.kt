package com.gao.fcmmonitor

import android.Manifest
import android.app.Activity
import android.app.AlertDialog
import android.app.TimePickerDialog
import android.content.Context
import android.content.pm.PackageManager
import android.graphics.Typeface
import android.graphics.drawable.Drawable
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.os.Bundle
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.Switch
import android.widget.TextView
import android.widget.Toast
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.util.Calendar
import java.util.Locale

class MainActivity : Activity() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private var refreshJob: Job? = null
    private var last: JSONObject? = null
    private var daemonRunning = false

    private lateinit var pal: Palette
    private val dp by lazy { resources.displayMetrics.density }
    private fun px(v: Int) = (v * dp).toInt()
    private val prefs by lazy { getSharedPreferences(MonitorService.PREFS, Context.MODE_PRIVATE) }

    // 状态卡
    private lateinit var badge: TextView
    private lateinit var title: TextView
    private lateinit var detail: TextView
    private lateinit var toggle: TextView
    // 数字卡
    private lateinit var tilePush: TextView
    private lateinit var tileClose: TextView
    private lateinit var tileUnblock: TextView
    // 图表
    private lateinit var delayChart: DelayChart
    private lateinit var delaySummary: TextView
    private lateinit var delayPick: TextView
    private lateinit var timeline: TimelineChart
    private lateinit var timelinePick: TextView
    private lateinit var recent: LinearLayout

    private val nameCache = HashMap<String, Pair<String, Drawable?>>()

    private fun appInfo(pkg: String): Pair<String, Drawable?> = nameCache.getOrPut(pkg) {
        try {
            val ai = packageManager.getApplicationInfo(pkg, 0)
            packageManager.getApplicationLabel(ai).toString() to packageManager.getApplicationIcon(ai)
        } catch (e: Exception) {
            pkg.substringAfterLast('.') to null
        }
    }

    private fun rounded(color: Int, radius: Int = 16) = GradientDrawable().apply {
        cornerRadius = px(radius).toFloat(); setColor(color)
    }

    private fun text(size: Float, color: Int, bold: Boolean = false) = TextView(this).apply {
        textSize = size; setTextColor(color)
        if (bold) typeface = Typeface.create(typeface, Typeface.BOLD)
    }

    private fun card(parent: LinearLayout, padV: Int = 16): LinearLayout {
        val c = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            background = rounded(pal.surface)
            setPadding(px(16), px(padV), px(16), px(padV))
        }
        parent.addView(c, LinearLayout.LayoutParams(-1, -2).apply { topMargin = px(12) })
        return c
    }

    private fun header(parent: LinearLayout, name: String): TextView {
        val right = text(12f, pal.textSecondary).apply { gravity = Gravity.END }
        parent.addView(LinearLayout(this).apply {
            gravity = Gravity.CENTER_VERTICAL
            addView(text(15f, pal.textPrimary, true).apply { text = name },
                LinearLayout.LayoutParams(0, -2, 1f))
            addView(right)
        }, LinearLayout.LayoutParams(-1, -2).apply { bottomMargin = px(10) })
        return right
    }

    private fun pill(label: String, fg: Int, bg: Int, onClick: () -> Unit) = text(14f, fg, true).apply {
        text = label
        gravity = Gravity.CENTER
        background = rounded(bg, 20)
        setPadding(px(18), px(9), px(18), px(9))
        setOnClickListener { onClick() }
    }

    private fun legendItem(color: Int, label: String) = LinearLayout(this).apply {
        gravity = Gravity.CENTER_VERTICAL
        addView(View(this@MainActivity).apply { background = rounded(color, 3) },
            LinearLayout.LayoutParams(px(12), px(12)).apply { marginEnd = px(5) })
        addView(text(12f, pal.textSecondary).apply { text = label })
        setPadding(0, 0, px(14), 0)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        pal = Palette(this)
        actionBar?.hide()
        window.statusBarColor = pal.page
        window.navigationBarColor = pal.page

        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(px(14), px(4), px(14), px(16))
        }

        // ── 状态卡 ──
        val status = card(root, 18)
        badge = text(22f, 0xFFFFFFFF.toInt(), true).apply { gravity = Gravity.CENTER }
        title = text(22f, pal.textPrimary, true)
        detail = text(14f, pal.textSecondary)
        status.addView(LinearLayout(this).apply {
            gravity = Gravity.CENTER_VERTICAL
            addView(badge, LinearLayout.LayoutParams(px(46), px(46)).apply { marginEnd = px(14) })
            addView(LinearLayout(this@MainActivity).apply {
                orientation = LinearLayout.VERTICAL
                addView(title); addView(detail)
            }, LinearLayout.LayoutParams(0, -2, 1f))
        })
        toggle = pill("启动", pal.textPrimary, pal.neutral) { onToggle() }
        status.addView(LinearLayout(this).apply {
            gravity = Gravity.END
            addView(toggle)
            addView(pill("立即检查", 0xFFFFFFFF.toInt(), pal.series) { onCheckNow() },
                LinearLayout.LayoutParams(-2, -2).apply { marginStart = px(10) })
        }, LinearLayout.LayoutParams(-1, -2).apply { topMargin = px(14) })

        // ── 今日数字 ──
        val tiles = LinearLayout(this)
        fun tile(label: String): TextView {
            val num = text(26f, pal.textPrimary, true).apply { text = "–" }
            tiles.addView(LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                background = rounded(pal.surface)
                setPadding(px(14), px(12), px(14), px(12))
                addView(num)
                addView(text(12f, pal.textSecondary).apply { text = label })
            }, LinearLayout.LayoutParams(0, -2, 1f).apply {
                if (tiles.childCount > 0) marginStart = px(10)
            })
            return num
        }
        tilePush = tile("今日推送")
        tileClose = tile("今日断线")
        tileUnblock = tile("自动放开拦截")
        root.addView(tiles, LinearLayout.LayoutParams(-1, -2).apply { topMargin = px(12) })

        // ── 推送延迟 ──
        val dc = card(root)
        delaySummary = header(dc, "推送延迟 · 24 小时")
        delayChart = DelayChart(this, pal) { appInfo(it).first }
        dc.addView(delayChart)
        delayPick = text(13f, pal.textPrimary).apply { text = "点按或左右拖动查看每条推送"; setPadding(0, px(6), 0, 0) }
        dc.addView(delayPick)
        dc.addView(LinearLayout(this).apply {
            setPadding(0, px(8), 0, 0)
            addView(legendItem(pal.series, "推送"))
            addView(legendItem(pal.critical, "超过 60 秒或被丢弃"))
        })
        delayChart.onPick = { s -> delayPick.text = s ?: "点按或左右拖动查看每条推送" }

        // ── 连接时间带 ──
        val tc = card(root)
        header(tc, "连接 · 24 小时")
        timeline = TimelineChart(this, pal)
        tc.addView(timeline)
        timelinePick = text(13f, pal.textPrimary).apply { text = "点按或左右拖动时间带查看当时的状态"; setPadding(0, px(6), 0, 0) }
        tc.addView(timelinePick)
        tc.addView(LinearLayout(this).apply {
            setPadding(0, px(8), 0, 0)
            addView(legendItem(pal.good, "已连接"))
            addView(legendItem(pal.warning, "三星拦截·已放开"))
            addView(legendItem(pal.critical, "断开 / 被断网"))
        })
        tc.addView(LinearLayout(this).apply {
            setPadding(0, px(4), 0, 0)
            addView(legendItem(pal.neutral, "无数据 / 未拦截"))
        })
        timeline.onPick = { s -> timelinePick.text = s ?: "" }

        // ── 最近推送 ──
        val rc = card(root)
        header(rc, "最近推送")
        recent = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        rc.addView(recent)

        // ── 底部入口 ──
        root.addView(LinearLayout(this).apply {
            gravity = Gravity.CENTER
            for ((label, fn) in listOf<Pair<String, () -> Unit>>(
                "详情" to ::showDetails, "日志" to ::showLog, "设置" to ::showSettings, "关于" to ::showAbout
            )) addView(text(15f, pal.series, true).apply {
                text = label; gravity = Gravity.CENTER
                setPadding(px(16), px(14), px(16), px(6))
                setOnClickListener { fn() }
            })
        })

        setContentView(ScrollView(this).apply {
            setBackgroundColor(pal.page)
            addView(root)
        })

        if (Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1)
        MonitorService.ensureRunning(this)
        render(null, "正在读取…")
    }

    override fun onResume() {
        super.onResume()
        refreshJob = scope.launch {
            while (isActive) {
                val (s, err) = withContext(Dispatchers.IO) { Keeper.snapshot() }
                render(s, err)
                delay(10_000)
            }
        }
    }

    override fun onPause() {
        refreshJob?.cancel()
        super.onPause()
    }

    override fun onDestroy() {
        scope.cancel()
        super.onDestroy()
    }

    private fun startOfToday(): Long = Calendar.getInstance().apply {
        set(Calendar.HOUR_OF_DAY, 0); set(Calendar.MINUTE, 0); set(Calendar.SECOND, 0)
    }.timeInMillis / 1000

    private fun render(s: JSONObject?, err: String) {
        last = s
        val sum = summarize(s, err)
        badge.background = GradientDrawable().apply { shape = GradientDrawable.OVAL; setColor(pal.level(sum.level)) }
        badge.text = when (sum.level) { Level.OK -> "✓"; Level.WARN -> "!"; Level.BAD -> "✕" }
        title.text = sum.title
        detail.text = sum.detail
        if (s == null) {
            detail.text = "${sum.detail}\n请确认已取得 root，并在 KernelSU 里给「FCM 监控」授权"
            return
        }
        daemonRunning = s.optBoolean("daemon_running")
        toggle.text = if (daemonRunning) "停止" else "启动"

        val now = s.optLong("time")
        val h = s.optJSONObject("history") ?: JSONObject()
        val pushes = mutableListOf<PushPt>()
        h.optJSONArray("pushes")?.let { a ->
            for (i in 0 until a.length()) {
                val p = a.getJSONArray(i)
                pushes += PushPt(p.getLong(0), p.getString(1), p.getDouble(2), p.getBoolean(3))
            }
        }
        // 历史记录每 3 分钟才落盘一次；把快照里 GMS 的实时推送合并进来，列表和图表就能跟上 10 秒刷新
        s.optJSONArray("pushes")?.let { a ->
            val seen = pushes.mapTo(HashSet()) { "${it.t}|${it.pkg}" }
            for (i in 0 until a.length()) {
                val p = a.getJSONObject(i)
                val pt = PushPt(p.optLong("t"), p.optString("pkg"), p.optDouble("delay_s"), p.optBoolean("dropped"))
                if (seen.add("${pt.t}|${pt.pkg}")) pushes += pt
            }
            pushes.sortBy { it.t }
        }
        val samples = mutableListOf<Sample>()
        h.optJSONArray("samples")?.let { a ->
            for (i in 0 until a.length()) {
                val r = a.getJSONArray(i)
                samples += Sample(r.getLong(0), r.getInt(1) == 1, r.getInt(2) == 1, r.getInt(3) == 1, r.getInt(4) == 1)
            }
        }
        val closes = mutableListOf<Long>()
        h.optJSONArray("closes")?.let { a -> for (i in 0 until a.length()) closes += a.getLong(i) }
        val unblocks = mutableListOf<Long>()
        h.optJSONArray("unblocks")?.let { a -> for (i in 0 until a.length()) unblocks += a.getLong(i) }

        val today = startOfToday()
        tilePush.text = pushes.count { it.t >= today }.toString()
        tileClose.text = closes.count { it >= today }.toString()
        tileUnblock.text = unblocks.count { it >= today }.toString()

        val from = now - 24 * 3600
        delayChart.from = from; delayChart.to = now
        delayChart.points = pushes
        val ds = pushes.map { it.delay }.sorted()
        delaySummary.text = if (ds.isEmpty()) "暂无数据" else
            "中位 ${ds[ds.size / 2]}秒 · 最长 ${ds.last().toInt()}秒 · 超时 ${pushes.count { it.delay > 60 || it.dropped }}"

        timeline.from = from; timeline.to = now
        timeline.closes = closes
        timeline.samples = samples
        if (samples.isNotEmpty() && timelinePick.text.startsWith("点按")) {
            timelinePick.text = "点按或左右拖动时间带查看当时的状态（已记录 ${dur(now - samples.first().t)}）"
        }

        recent.removeAllViews()
        val rows = pushes.takeLast(5).reversed()
        if (rows.isEmpty()) recent.addView(text(13f, pal.textSecondary).apply { text = "暂无" })
        for (p in rows) {
            val (name, icon) = appInfo(p.pkg)
            val late = p.delay > 60 || p.dropped
            recent.addView(LinearLayout(this).apply {
                gravity = Gravity.CENTER_VERTICAL
                setPadding(0, px(6), 0, px(6))
                addView(ImageView(this@MainActivity).apply { setImageDrawable(icon) },
                    LinearLayout.LayoutParams(px(28), px(28)).apply { marginEnd = px(12) })
                addView(text(15f, pal.textPrimary).apply { text = name; isSingleLine = true },
                    LinearLayout.LayoutParams(0, -2, 1f))
                addView(text(13f, pal.textSecondary).apply { text = hm(p.t) },
                    LinearLayout.LayoutParams(-2, -2).apply { marginEnd = px(12) })
                if (late) addView(View(this@MainActivity).apply {
                    background = GradientDrawable().apply { shape = GradientDrawable.OVAL; setColor(pal.critical) }
                }, LinearLayout.LayoutParams(px(8), px(8)).apply { marginEnd = px(6) })
                addView(text(14f, pal.textPrimary, late).apply {
                    text = if (p.dropped) "被丢弃" else if (p.delay < 1) "${p.delay}秒" else "${p.delay.toInt()}秒"
                    gravity = Gravity.END
                    minWidth = px(48)
                })
            })
        }
    }

    // ── 二级页面 ──

    private fun dialogText(body: String): View = ScrollView(this).apply {
        addView(TextView(this@MainActivity).apply {
            text = body; textSize = 14f; setTextIsSelectable(true)
            setLineSpacing(px(3).toFloat(), 1f)
            setPadding(px(22), px(12), px(22), px(12))
        })
    }

    private fun showDetails() {
        val s = last ?: return
        val now = s.optLong("time")
        val g = s.optJSONObject("gcm") ?: JSONObject()
        val sam = s.optJSONObject("samsung") ?: JSONObject()
        val st = s.optJSONObject("status")
        val body = buildString {
            append("【连接】\n")
            if (g.optBoolean("connected")) {
                append("${g.optString("host")}:${g.optInt("port")}\nIP ${g.optString("ip")} · ${if (g.optBoolean("vpn")) "经代理" else "直连"}\n")
                append("网络 ${g.optString("network").removePrefix("GcmNetwork")}\n")
                if (g.optLong("connected_at") > 0) append("本次连接 ${dur(now - g.optLong("connected_at"))}\n")
            } else append("未连接 ${g.optString("error")}\n")
            if (g.optLong("last_server_rx") > 0) append("最近收到服务器数据 ${dur(now - g.optLong("last_server_rx"))}前\n")
            if (g.optString("last_close").isNotEmpty()) append("上次断开 ${g.optString("last_close")}\n")
            append("\n【三星拦截】\n")
            if (!sam.optBoolean("present")) append("本机没有该模块\n") else {
                append(if (sam.optBoolean("limit")) "三星判定：谷歌不可用，处于限制状态\n" else "三星判定：谷歌可用，未限制\n")
                append("三星记录的充电状态：${if (sam.optBoolean("charging")) "充电中" else "未充电"}（以三星收到的广播为准，可能与实际不同）\n")
                append("GMS 联网：${if (sam.optBoolean("gms_can_connect")) "正常" else "被拦截"}\n")
                append("端口放行规则 ${s.optInt("fw_rules")}/6\n")
            }
            append("\n【守护进程】\n")
            append(if (s.optBoolean("daemon_running")) "运行中 · 进程 ${s.optInt("daemon_pid")}\n" else "未运行\n")
            if (s.optBoolean("disabled")) append("检查已暂停（存在 disable 文件）\n")
            if (st != null) {
                append("版本 ${st.optString("version")} · 已检查 ${st.optInt("checks")} 轮\n")
                append("主动心跳 ${st.optInt("heartbeats")} · 假在线 ${st.optInt("zombies")}\n")
                append("重连 ${st.optInt("reconnects")}（失败 ${st.optInt("reconnect_fail")}）· 补规则 ${st.optInt("firewall_fixes")}\n")
                append("累计放开三星拦截 ${st.optInt("samsung_unblocks")} 次\n")
                append("上次检查：${st.optString("last_check")}\n")
                append("熄屏唤醒定时器：${if (st.optBoolean("wakeable_timer")) "可用" else "不可用"}\n")

                val rhythm = Status.of(st)
                append("\n【检测节奏】\n")
                append("当前检查间隔：${if (rhythm.intervalMin > 0) "${rhythm.intervalMin} 分钟" else "未知"}\n")
                append("免检测：${when {
                    !rhythm.quiet -> "否"
                    rhythm.quietReason == "night-power-save" -> "是 · 夜间省电中"
                    rhythm.quietUntil.isNotEmpty() -> "是 · 免检测至 ${rhythm.quietUntil}"
                    else -> "是 · 手动时段"
                }}\n")
                append("退避等级：${rhythm.backoffLevel}\n")
                append("联网受限：${if (rhythm.restricted) "是" else "否"}\n")
                append("本轮轻量探测：${if (rhythm.probe) "是" else "否"}\n")
                append("普通省电模式：${if (rhythm.powerSave) "已开启" else "未开启"}（不影响检测）\n")
            }
        }
        AlertDialog.Builder(this).setTitle("详情").setView(dialogText(body.trim()))
            .setPositiveButton("关闭", null).show()
    }

    private fun showLog() {
        scope.launch {
            val t = withContext(Dispatchers.IO) { Keeper.log() }
            AlertDialog.Builder(this@MainActivity).setTitle("事件日志")
                .setView(dialogText(t.lines().reversed().joinToString("\n").ifEmpty { "日志为空" }))
                .setPositiveButton("关闭", null).show()
        }
    }

    private fun showSettings() {
        scope.launch {
            val (cfg, _) = withContext(Dispatchers.IO) { Keeper.readConfig() }
            savePrefs(cfg)
            settingsDialog(cfg)
        }
    }

    private fun savePrefs(cfg: Keeper.Config) {
        prefs.edit()
            .putBoolean(MonitorService.KEY_QUIET_ENABLED, cfg.quietEnabled)
            .putString(MonitorService.KEY_QUIET_START, cfg.quietStart)
            .putString(MonitorService.KEY_QUIET_END, cfg.quietEnd)
            .putBoolean(MonitorService.KEY_NIGHT_AUTO, cfg.nightAutoEnabled)
            .putBoolean(MonitorService.KEY_BACKOFF, cfg.backoffEnabled)
            .apply()
    }

    private fun pickTime(cur: String, onPicked: (String) -> Unit) {
        val h = cur.substringBefore(':').toIntOrNull() ?: 0
        val m = cur.substringAfter(':', "0").toIntOrNull() ?: 0
        TimePickerDialog(this, { _, hh, mm ->
            onPicked(String.format(Locale.US, "%02d:%02d", hh, mm))
        }, h, m, true).show()
    }

    private fun settingsDialog(cfg: Keeper.Config) {
        var cur = cfg
        fun persist() {
            val snapshot = cur
            savePrefs(snapshot)
            scope.launch {
                val r = withContext(Dispatchers.IO) { Keeper.saveConfig(this@MainActivity, snapshot) }
                Toast.makeText(this@MainActivity,
                    if (r.code == 0) "已保存" else "保存失败，需要 root", Toast.LENGTH_SHORT).show()
            }
        }
        fun hint(s: String) = TextView(this).apply {
            text = s
            textSize = 13f
            setPadding(0, px(4), 0, px(10))
        }

        val startBtn = pill(cur.quietStart, pal.textPrimary, pal.neutral) {}
        val endBtn = pill(cur.quietEnd, pal.textPrimary, pal.neutral) {}
        startBtn.setOnClickListener {
            pickTime(cur.quietStart) { v -> cur = cur.copy(quietStart = v); startBtn.text = v; persist() }
        }
        endBtn.setOnClickListener {
            pickTime(cur.quietEnd) { v -> cur = cur.copy(quietEnd = v); endBtn.text = v; persist() }
        }

        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(px(22), px(12), px(22), px(4))
            addView(Switch(this@MainActivity).apply {
                text = "免检测时段"
                textSize = 15f
                isChecked = cur.quietEnabled
                setOnCheckedChangeListener { _, on -> cur = cur.copy(quietEnabled = on); persist() }
            })
            addView(LinearLayout(this@MainActivity).apply {
                gravity = Gravity.CENTER_VERTICAL
                addView(text(14f, pal.textPrimary).apply { text = "起始" })
                addView(startBtn, LinearLayout.LayoutParams(-2, -2).apply { marginStart = px(8); marginEnd = px(18) })
                addView(text(14f, pal.textPrimary).apply { text = "结束" })
                addView(endBtn, LinearLayout.LayoutParams(-2, -2).apply { marginStart = px(8) })
            })
            addView(hint("时段内守护程序完全不检测；起止时间跨零点（如 23:00 到 07:00）同样生效。"))
            addView(Switch(this@MainActivity).apply {
                text = "自动识别夜间省电"
                textSize = 15f
                isChecked = cur.nightAutoEnabled
                setOnCheckedChangeListener { _, on -> cur = cur.copy(nightAutoEnabled = on); persist() }
            })
            addView(hint(if (Status.of(last?.optJSONObject("status")).nightCalibrated)
                "系统进入夜间省电时不检测；普通省电模式仍正常检测" else "未标定，暂不可用"))
            addView(Switch(this@MainActivity).apply {
                text = "联网受限时间隔自动拉长"
                textSize = 15f
                isChecked = cur.backoffEnabled
                setOnCheckedChangeListener { _, on -> cur = cur.copy(backoffEnabled = on); persist() }
            })
            addView(hint("受限时间隔按 3→6→12→24→48→60 分钟逐级拉长，并改走轻量探测；恢复后自动回到 3 分钟。"))
            addView(Switch(this@MainActivity).apply {
                text = "取得 root 后自动启动守护进程"
                textSize = 15f
                isChecked = prefs.getBoolean(MonitorService.KEY_AUTOSTART, true)
                setOnCheckedChangeListener { _, on -> prefs.edit().putBoolean(MonitorService.KEY_AUTOSTART, on).apply() }
            })
            addView(TextView(this@MainActivity).apply {
                textSize = 13f
                setPadding(0, px(4), 0, 0)
                text = "开机后 App 在后台每分钟（亮屏时）探测一次 root，拿到后若守护进程没在运行就自动启动。\n在主页点「停止」后，本次开机内不再自动启动。"
            })
        }
        AlertDialog.Builder(this).setTitle("设置").setView(ScrollView(this).apply { addView(box) })
            .setPositiveButton("完成", null).show()
    }

    private fun showAbout() {
        val ver = try { packageManager.getPackageInfo(packageName, 0).versionName } catch (e: Exception) { "?" }
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(px(22), px(18), px(22), px(4))
            addView(ImageView(this@MainActivity).apply {
                setImageDrawable(packageManager.getApplicationIcon(applicationInfo))
            }, LinearLayout.LayoutParams(px(64), px(64)))
            addView(TextView(this@MainActivity).apply {
                text = "FCM 监控"; textSize = 20f; typeface = Typeface.DEFAULT_BOLD
                gravity = Gravity.CENTER; setPadding(0, px(8), 0, 0)
            })
            addView(TextView(this@MainActivity).apply {
                text = "版本 $ver"; textSize = 13f; gravity = Gravity.CENTER
            })
            addView(TextView(this@MainActivity).apply {
                textSize = 14f
                setLineSpacing(px(3).toFloat(), 1f)
                setPadding(0, px(16), 0, 0)
                text = ABOUT
            })
            addView(TextView(this@MainActivity).apply {
                textSize = 14f; setTextIsSelectable(true)
                setPadding(0, px(16), 0, px(8))
                text = "项目开发：Sl11p <renzhengfei@msn.com>"
            })
        }
        AlertDialog.Builder(this).setTitle("关于").setView(ScrollView(this).apply { addView(box) })
            .setPositiveButton("关闭", null).show()
    }

    private fun runAction(label: String, block: () -> Keeper.Result) {
        detail.text = "$label…"
        scope.launch {
            val r = withContext(Dispatchers.IO) { block() }
            if (r.code != 0) AlertDialog.Builder(this@MainActivity).setTitle("$label 失败")
                .setMessage(r.out.ifEmpty { "退出码 ${r.code}" }).setPositiveButton("好", null).show()
            delay(1500)
            val (s, err) = withContext(Dispatchers.IO) { Keeper.snapshot() }
            render(s, err)
        }
    }

    private fun onToggle() {
        if (daemonRunning) {
            prefs.edit().putBoolean(MonitorService.KEY_USER_STOPPED, true).apply()
            runAction("停止") { Keeper.stop() }
        } else {
            prefs.edit().putBoolean(MonitorService.KEY_USER_STOPPED, false).apply()
            runAction("启动") { Keeper.start(this@MainActivity) }
        }
    }

    private fun onCheckNow() = runAction("立即检查") { Keeper.checkNow() }

    companion object {
        private const val ABOUT = "让国行三星手机在不开代理的情况下也能及时收到 Google 推送（FCM）。\n\n" +
            "三星国行系统在「没充电且访问不了 Google」时会切断 Google Play 服务的联网，" +
            "推送因此中断或积压。本应用内置一个 root 守护程序：每 3 分钟检查一次，" +
            "发现被拦截就放开；替 Google Play 服务发心跳，连接假在线时强制重连；" +
            "必要时自动换一个能直连的推送服务器地址。\n\n" +
            "应用本身负责显示状态和图表、启动或停止守护程序；取得 root 后会自动拉起守护程序。" +
            "应用被杀后台不影响保活。重启手机后需要重新取得 root。"
    }
}
