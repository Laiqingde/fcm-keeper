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
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject
import java.util.Calendar
import java.util.Locale

private data class PushRow(val push: PushPt, val name: String, val icon: Drawable?)
private data class AppEntry(val pkg: String, val name: String, val icon: Drawable?, val todayCount: Int)

/** 快照在 IO 线程解析好的数据，render 只做界面绑定。 */
private data class ParsedSnapshot(
    val json: JSONObject,
    val now: Long,
    val pushes: List<PushPt>,
    val samples: List<Sample>,
    val closes: List<Long>,
    val unblocks: List<Long>,
    val recent: List<PushRow>,
    val apps: List<AppEntry>,
)

class MainActivity : Activity() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private var refreshJob: Job? = null
    private var persistJob: Job? = null
    private var pendingConfig: Keeper.Config? = null
    private val refreshSignal = Channel<Unit>(Channel.CONFLATED)
    private val historyLock = Any()
    private var historyJson: JSONObject? = null
    private var lastHistoryAt = 0L
    private var fcmPackages: Set<String> = emptySet()
    private var forceHistory = false
    private var detailJson: JSONObject? = null
    private var last: JSONObject? = null
    private var daemonRunning = false

    // 标签页
    private lateinit var tabButtons: List<TextView>
    private lateinit var detailScroll: ScrollView
    private lateinit var logScroll: ScrollView
    private lateinit var settingsScroll: ScrollView
    private lateinit var detailBody: TextView
    private lateinit var logBody: TextView
    private lateinit var settingsBox: LinearLayout
    private var activeTab = 0
    private var logJob: Job? = null

    private lateinit var pal: Palette
    private val dp by lazy { resources.displayMetrics.density }
    private fun px(v: Int) = (v * dp).toInt()
    private val prefs by lazy { getSharedPreferences(MonitorService.PREFS, Context.MODE_PRIVATE) }

    // 状态卡
    private lateinit var badge: TextView
    private lateinit var title: TextView
    private lateinit var detail: TextView
    private lateinit var updated: TextView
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
    private lateinit var recentSummary: TextView
    private lateinit var recent: LinearLayout
    private lateinit var recentPager: LinearLayout
    private lateinit var recentPrev: TextView
    private lateinit var recentNext: TextView
    private lateinit var recentPageInfo: TextView
    private var recentRows: List<PushRow> = emptyList()
    private var recentPage = 0
    private var recentSig = ""
    // 在用的 FCM 应用
    private lateinit var appSummary: TextView
    private lateinit var appWithBtn: TextView
    private lateinit var appAllBtn: TextView
    private lateinit var appsList: LinearLayout
    private var lastApps: List<AppEntry> = emptyList()
    private var appFilter = 0 // 0 有推送记录，1 全部已接入
    private var appsSig = ""

    private val nameCache = HashMap<String, Pair<String, Drawable?>>()

    private fun appInfo(pkg: String): Pair<String, Drawable?> = synchronized(nameCache) {
        nameCache.getOrPut(pkg) {
            try {
                val ai = packageManager.getApplicationInfo(pkg, 0)
                packageManager.getApplicationLabel(ai).toString() to packageManager.getApplicationIcon(ai)
            } catch (e: Exception) {
                pkg.substringAfterLast('.') to null
            }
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
            setBackgroundColor(pal.page)
        }
        root.addView(LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(px(16), px(12), px(16), px(8))
            addView(text(24f, pal.textPrimary, true).apply { text = "FCM 监控" })
            addView(text(12f, pal.textSecondary).apply {
                text = "国行三星推送保活 · 状态、日志与设置"
                setPadding(0, px(2), 0, 0)
            })
        })

        val tabRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(px(14), 0, px(14), px(6))
        }
        tabButtons = listOf("详情", "日志", "设置").mapIndexed { i, name ->
            text(15f, pal.textSecondary, true).apply {
                text = name
                gravity = Gravity.CENTER
                setPadding(0, px(10), 0, px(10))
                setOnClickListener { selectTab(i) }
            }.also { tv ->
                tabRow.addView(tv, LinearLayout.LayoutParams(0, -2, 1f).apply {
                    if (i > 0) marginStart = px(8)
                })
            }
        }
        root.addView(tabRow, LinearLayout.LayoutParams(-1, -2))

        val content = FrameLayout(this)
        root.addView(content, LinearLayout.LayoutParams(-1, 0, 1f))

        // ── 详情页 ──
        val detailContent = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(px(14), px(4), px(14), px(16))
        }
        detailScroll = ScrollView(this).apply {
            addView(detailContent)
            visibility = View.GONE
        }
        content.addView(detailScroll, FrameLayout.LayoutParams(-1, -1))

        // ── 状态卡 ──
        val status = card(detailContent, 18)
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
        updated = text(12f, pal.textSecondary)
        status.addView(LinearLayout(this).apply {
            gravity = Gravity.CENTER_VERTICAL
            addView(updated, LinearLayout.LayoutParams(0, -2, 1f))
            addView(text(13f, pal.series, true).apply {
                text = "刷新"
                setPadding(px(10), px(4), 0, px(4))
                setOnClickListener { onRefresh() }
            })
        }, LinearLayout.LayoutParams(-1, -2).apply { topMargin = px(8) })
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
        detailContent.addView(tiles, LinearLayout.LayoutParams(-1, -2).apply { topMargin = px(12) })

        // ── 推送延迟 ──
        val dc = card(detailContent)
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
        val tc = card(detailContent)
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
        val rc = card(detailContent)
        recentSummary = header(rc, "最近推送")
        recent = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        rc.addView(recent)
        recentPrev = pill("上一页", pal.textPrimary, pal.neutral) { goRecentPage(-1) }
        recentNext = pill("下一页", pal.textPrimary, pal.neutral) { goRecentPage(1) }
        recentPageInfo = text(13f, pal.textSecondary).apply { gravity = Gravity.CENTER }
        recentPager = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, px(10), 0, 0)
            addView(recentPrev)
            addView(recentPageInfo, LinearLayout.LayoutParams(0, -2, 1f))
            addView(recentNext)
        }
        rc.addView(recentPager)

        // ── 在用 FCM 应用 ──
        val ac = card(detailContent)
        appSummary = header(ac, "在用的 FCM 应用")
        appWithBtn = pill("有推送记录", 0xFFFFFFFF.toInt(), pal.series) {
            if (appFilter != 0) { appFilter = 0; appsSig = ""; renderApps() }
        }
        appAllBtn = pill("全部已接入", pal.textPrimary, pal.neutral) {
            if (appFilter != 1) { appFilter = 1; appsSig = ""; renderApps() }
        }
        ac.addView(LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            addView(appWithBtn)
            addView(appAllBtn, LinearLayout.LayoutParams(-2, -2).apply { marginStart = px(8) })
        })
        appsList = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(0, px(8), 0, 0)
        }
        ac.addView(appsList)
        ac.addView(text(12f, pal.textSecondary).apply {
            text = "按应用清单里的 FCM 接收组件判断（c2dm.intent.RECEIVE / firebase.MESSAGING_EVENT）。标绿的是今天真的收到过推送的。"
            setLineSpacing(px(2).toFloat(), 1f)
            setPadding(0, px(10), 0, 0)
        })

        // ── 详细状态 ──
        val dc2 = card(detailContent)
        header(dc2, "详细状态")
        detailBody = text(13f, pal.textPrimary).apply {
            setTextIsSelectable(true)
            setLineSpacing(px(3).toFloat(), 1f)
        }
        dc2.addView(detailBody)

        // ── 日志页 ──
        val logContent = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(px(14), px(4), px(14), px(16))
        }
        val logCard = card(logContent)
        val logRefresh = header(logCard, "事件日志")
        logRefresh.text = "刷新"
        logRefresh.setTextColor(pal.series)
        logRefresh.setPadding(px(10), px(4), 0, px(4))
        logRefresh.setOnClickListener { loadLog() }
        logBody = text(13f, pal.textPrimary).apply {
            text = "切换到日志页时读取"
            setTextIsSelectable(true)
            setLineSpacing(px(3).toFloat(), 1f)
        }
        logCard.addView(logBody)
        logScroll = ScrollView(this).apply {
            addView(logContent)
            visibility = View.GONE
        }
        content.addView(logScroll, FrameLayout.LayoutParams(-1, -1))

        // ── 设置页 ──
        val settingsContent = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(px(14), px(4), px(14), px(16))
        }
        settingsBox = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        settingsContent.addView(settingsBox)
        settingsScroll = ScrollView(this).apply {
            addView(settingsContent)
            visibility = View.GONE
        }
        content.addView(settingsScroll, FrameLayout.LayoutParams(-1, -1))

        setContentView(root)

        if (Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1)
        MonitorService.ensureRunning(this)
        renderLoading()
        selectTab(0, trigger = false)
    }

    private fun selectTab(index: Int, trigger: Boolean = true) {
        activeTab = index
        for ((i, tv) in tabButtons.withIndex()) {
            val on = i == index
            tv.setTextColor(if (on) pal.textPrimary else pal.textSecondary)
            tv.background = if (on) rounded(pal.surface, 20) else null
            tv.typeface = Typeface.create(Typeface.DEFAULT, if (on) Typeface.BOLD else Typeface.NORMAL)
        }
        detailScroll.visibility = if (index == 0) View.VISIBLE else View.GONE
        logScroll.visibility = if (index == 1) View.VISIBLE else View.GONE
        settingsScroll.visibility = if (index == 2) View.VISIBLE else View.GONE
        if (!trigger) return
        when (index) {
            0 -> {
                forceHistory = true
                refreshSignal.trySend(Unit)
            }
            1 -> loadLog()
            2 -> loadSettingsPage()
        }
    }

    override fun onResume() {
        super.onResume()
        while (refreshSignal.tryReceive().isSuccess) {}
        forceHistory = true
        refreshJob = scope.launch {
            while (isActive) {
                refreshOnce()
                withTimeoutOrNull(10_000) { refreshSignal.receive() }
            }
        }
    }

    private suspend fun refreshOnce() {
        val force = forceHistory
        forceHistory = false
        val (p, err) = withContext(Dispatchers.IO) {
            val now = System.currentTimeMillis()
            val needHistory = force || synchronized(historyLock) {
                historyJson == null || now - lastHistoryAt >= HISTORY_REFRESH_MS
            }
            // 需要历史时直接拉完整快照：一次调用同时拿到历史与详细状态字段
            val (s, e) = if (needHistory) Keeper.snapshot() else Keeper.snapshotLight()
            if (s == null) return@withContext null to e
            if (needHistory) {
                val fcm = queryFcmPackages()
                s.optJSONObject("history")?.let { h ->
                    synchronized(historyLock) {
                        historyJson = h
                        detailJson = s
                        fcmPackages = fcm
                        lastHistoryAt = now
                    }
                }
            }
            val hist = synchronized(historyLock) { historyJson }
            val fcm = synchronized(historyLock) { fcmPackages }
            parse(s, hist, fcm) to ""
        }
        render(p, err)
    }

    private fun onRefresh() {
        updated.text = "正在刷新…"
        forceHistory = true
        refreshSignal.trySend(Unit)
    }

    override fun onPause() {
        refreshJob?.cancel()
        super.onPause()
    }

    override fun onDestroy() {
        // 页面销毁会取消 scope；防抖窗口内还没写盘的配置补写一次
        pendingConfig?.let { pending ->
            pendingConfig = null
            persistJob?.cancel()
            CoroutineScope(SupervisorJob() + Dispatchers.IO).launch {
                Keeper.saveConfig(applicationContext, pending)
            }
        }
        scope.cancel()
        super.onDestroy()
    }

    private fun startOfToday(): Long = Calendar.getInstance().apply {
        set(Calendar.HOUR_OF_DAY, 0); set(Calendar.MINUTE, 0); set(Calendar.SECOND, 0)
    }.timeInMillis / 1000

    /** 按应用清单里的 FCM 接收组件筛选接入 FCM 的应用（只在 IO 线程调用）。 */
    private fun queryFcmPackages(): Set<String> {
        val out = HashSet<String>()
        val flags = PackageManager.MATCH_DISABLED_COMPONENTS
        try {
            packageManager.queryBroadcastReceivers(
                android.content.Intent("com.google.android.c2dm.intent.RECEIVE"), flags
            ).forEach { out += it.activityInfo.packageName }
        } catch (_: Exception) {
        }
        try {
            packageManager.queryIntentServices(
                android.content.Intent("com.google.firebase.MESSAGING_EVENT"), flags
            ).forEach { out += it.serviceInfo.packageName }
        } catch (_: Exception) {
        }
        out.remove(packageName)
        return out
    }

    /** 在 IO 线程解析快照，避免主线程处理历史 JSON 与查应用信息。 */
    private fun parse(s: JSONObject, history: JSONObject?, fcmPackages: Set<String>): ParsedSnapshot {
        val now = s.optLong("time")
        val h = history ?: JSONObject()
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
        val recent = pushes.takeLast(RECENT_MAX).reversed().map { p ->
            val (name, icon) = appInfo(p.pkg)
            PushRow(p, name, icon)
        }
        val today = startOfToday()
        val counts = HashMap<String, Int>()
        for (p in pushes) if (p.t >= today) counts[p.pkg] = (counts[p.pkg] ?: 0) + 1
        val pkgs = LinkedHashSet<String>()
        pkgs.addAll(fcmPackages)
        pkgs.addAll(counts.keys)
        val apps = pkgs.map { pkg ->
            val (name, icon) = appInfo(pkg)
            AppEntry(pkg, name, icon, counts[pkg] ?: 0)
        }.sortedWith(compareByDescending<AppEntry> { it.todayCount }.thenBy { it.name })
        return ParsedSnapshot(s, now, pushes, samples, closes, unblocks, recent, apps)
    }

    private fun resetContent() {
        tilePush.text = "–"; tileClose.text = "–"; tileUnblock.text = "–"
        delaySummary.text = "暂无数据"
        val now = System.currentTimeMillis() / 1000
        val from = now - 24 * 3600
        delayChart.from = from; delayChart.to = now; delayChart.points = emptyList()
        delayPick.text = "点按或左右拖动查看每条推送"
        timeline.from = from; timeline.to = now; timeline.samples = emptyList(); timeline.closes = emptyList()
        timelinePick.text = "点按或左右拖动时间带查看当时的状态"
        recentRows = emptyList(); recentPage = 0; recentSig = "empty"
        recentSummary.text = ""
        recent.removeAllViews()
        recent.addView(text(13f, pal.textSecondary).apply { text = "暂无" })
        recentPager.visibility = View.GONE
        lastApps = emptyList(); appsSig = ""
        appSummary.text = ""
        appsList.removeAllViews()
        appsList.addView(text(13f, pal.textSecondary).apply { text = "暂无" })
        detailBody.text = "暂无数据"
    }

    private fun renderLoading() {
        badge.background = GradientDrawable().apply { shape = GradientDrawable.OVAL; setColor(pal.neutral) }
        badge.setTextColor(pal.textSecondary)
        badge.text = "…"
        title.text = "正在读取…"
        detail.text = ""
        updated.text = "正在读取…"
        resetContent()
    }

    private fun render(p: ParsedSnapshot?, err: String) {
        val s = p?.json
        val sum = summarize(s, err)
        badge.background = GradientDrawable().apply { shape = GradientDrawable.OVAL; setColor(pal.level(sum.level)) }
        badge.setTextColor(0xFFFFFFFF.toInt())
        badge.text = when (sum.level) { Level.OK -> "✓"; Level.WARN -> "!"; Level.BAD -> "✕" }
        title.text = sum.title
        if (p == null) {
            detail.text = "${sum.detail}\n请确认已取得 root，并在 KernelSU 里给「FCM 监控」授权"
            // 刷新失败保留上次数据，仅在顶部标注可能过时
            updated.text = last?.let { "数据可能过时 · 上次更新 ${hm(it.optLong("time"))}" } ?: "更新失败"
            return
        }
        last = s
        detail.text = sum.detail
        updated.text = "上次更新 ${hm(p.now)}"
        daemonRunning = p.json.optBoolean("daemon_running")
        toggle.text = if (daemonRunning) "停止" else "启动"

        val today = startOfToday()
        tilePush.text = p.pushes.count { it.t >= today }.toString()
        tileClose.text = p.closes.count { it >= today }.toString()
        tileUnblock.text = p.unblocks.count { it >= today }.toString()

        val from = p.now - 24 * 3600
        delayChart.from = from; delayChart.to = p.now
        delayChart.points = p.pushes
        val ds = p.pushes.map { it.delay }.sorted()
        delaySummary.text = if (ds.isEmpty()) "暂无数据" else
            "中位 ${ds[ds.size / 2]}秒 · 最长 ${ds.last().toInt()}秒 · 超时 ${p.pushes.count { it.delay > 60 || it.dropped }}"

        timeline.from = from; timeline.to = p.now
        timeline.closes = p.closes
        timeline.samples = p.samples
        if (p.samples.isNotEmpty() && (timelinePick.text.startsWith("点按") || timelinePick.text.endsWith("无数据"))) {
            timelinePick.text = "点按或左右拖动时间带查看当时的状态（已记录 ${dur(p.now - p.samples.first().t)}）"
        }

        recentRows = p.recent
        val pages = maxOf(1, (recentRows.size + RECENT_PAGE_SIZE - 1) / RECENT_PAGE_SIZE)
        if (recentPage >= pages) recentPage = pages - 1
        renderRecent()
        lastApps = p.apps
        renderApps()
        detailBody.text = buildDetailText(detailJson ?: p.json)
    }

    private fun renderRecent() {
        val rows = recentRows
        if (rows.isEmpty()) {
            recentSummary.text = ""
            if (recentSig != "empty") {
                recentSig = "empty"
                recent.removeAllViews()
                recent.addView(text(13f, pal.textSecondary).apply { text = "暂无" })
            }
            recentPager.visibility = View.GONE
            return
        }
        recentSummary.text = "最近 ${rows.size} 条"
        val pages = (rows.size + RECENT_PAGE_SIZE - 1) / RECENT_PAGE_SIZE
        val page = recentPage.coerceIn(0, pages - 1)
        recentPager.visibility = if (pages > 1) View.VISIBLE else View.GONE
        recentPageInfo.text = "第 ${page + 1} / $pages 页"
        recentPrev.isEnabled = page > 0
        recentPrev.alpha = if (page > 0) 1f else 0.35f
        recentNext.isEnabled = page < pages - 1
        recentNext.alpha = if (page < pages - 1) 1f else 0.35f

        val slice = rows.drop(page * RECENT_PAGE_SIZE).take(RECENT_PAGE_SIZE)
        val sig = "$page|" + slice.joinToString("|") {
            "${it.push.t}:${it.push.pkg}:${it.push.delay}:${it.push.dropped}"
        }
        if (sig == recentSig) return
        recentSig = sig
        recent.removeAllViews()
        for (row in slice) {
            val pt = row.push
            val late = pt.delay > 60 || pt.dropped
            recent.addView(LinearLayout(this).apply {
                gravity = Gravity.CENTER_VERTICAL
                setPadding(0, px(6), 0, px(6))
                addView(ImageView(this@MainActivity).apply { setImageDrawable(row.icon) },
                    LinearLayout.LayoutParams(px(28), px(28)).apply { marginEnd = px(12) })
                addView(text(15f, pal.textPrimary).apply { text = row.name; isSingleLine = true },
                    LinearLayout.LayoutParams(0, -2, 1f))
                addView(text(13f, pal.textSecondary).apply { text = hm(pt.t) },
                    LinearLayout.LayoutParams(-2, -2).apply { marginEnd = px(12) })
                if (late) addView(View(this@MainActivity).apply {
                    background = GradientDrawable().apply { shape = GradientDrawable.OVAL; setColor(pal.critical) }
                }, LinearLayout.LayoutParams(px(8), px(8)).apply { marginEnd = px(6) })
                addView(text(14f, pal.textPrimary, late).apply {
                    text = if (pt.dropped) "被丢弃" else if (pt.delay < 1) "${pt.delay}秒" else "${pt.delay.toInt()}秒"
                    gravity = Gravity.END
                    minWidth = px(48)
                })
            })
        }
    }

    private fun goRecentPage(delta: Int) {
        val pages = maxOf(1, (recentRows.size + RECENT_PAGE_SIZE - 1) / RECENT_PAGE_SIZE)
        val target = (recentPage + delta).coerceIn(0, pages - 1)
        if (target == recentPage) return
        recentPage = target
        renderRecent()
    }

    private fun renderApps() {
        val withCount = lastApps.count { it.todayCount > 0 }
        appSummary.text = "有推送记录 $withCount 个 · 已接入共 ${lastApps.size} 个"
        appWithBtn.background = rounded(if (appFilter == 0) pal.series else pal.neutral, 20)
        appWithBtn.setTextColor(if (appFilter == 0) 0xFFFFFFFF.toInt() else pal.textPrimary)
        appAllBtn.background = rounded(if (appFilter == 1) pal.series else pal.neutral, 20)
        appAllBtn.setTextColor(if (appFilter == 1) 0xFFFFFFFF.toInt() else pal.textPrimary)
        val rows = if (appFilter == 0) lastApps.filter { it.todayCount > 0 } else lastApps
        val sig = "$appFilter|" + rows.joinToString("|") { "${it.pkg}:${it.todayCount}" }
        if (sig == appsSig) return
        appsSig = sig
        appsList.removeAllViews()
        if (rows.isEmpty()) {
            appsList.addView(text(13f, pal.textSecondary).apply {
                text = if (appFilter == 0) "今日暂无推送记录" else "未发现接入 FCM 的应用"
            })
            return
        }
        for (app in rows) {
            appsList.addView(LinearLayout(this).apply {
                gravity = Gravity.CENTER_VERTICAL
                setPadding(0, px(6), 0, px(6))
                addView(ImageView(this@MainActivity).apply { setImageDrawable(app.icon) },
                    LinearLayout.LayoutParams(px(28), px(28)).apply { marginEnd = px(12) })
                addView(text(15f, pal.textPrimary).apply { text = app.name; isSingleLine = true },
                    LinearLayout.LayoutParams(0, -2, 1f))
                addView(text(13f, if (app.todayCount > 0) pal.good else pal.textSecondary).apply {
                    text = if (app.todayCount > 0) "今日 ${app.todayCount} 条" else "已接入"
                })
            })
        }
    }

    // ── 标签页内容 ──

    private fun loadLog() {
        logJob?.cancel()
        logBody.text = "正在读取…"
        logJob = scope.launch {
            val t = withContext(Dispatchers.IO) { Keeper.log() }
            logBody.text = t.lines().reversed().joinToString("\n").ifEmpty { "日志为空" }
        }
    }

    private fun loadSettingsPage() {
        val pending = pendingConfig
        if (pending != null) {
            buildSettingsPage(pending)
            return
        }
        settingsBox.removeAllViews()
        settingsBox.addView(text(13f, pal.textSecondary).apply {
            text = "正在读取设置…"
            setPadding(px(4), px(12), px(4), px(12))
        })
        scope.launch {
            val (cfg, _) = withContext(Dispatchers.IO) { Keeper.readConfig() }
            if (activeTab != 2) return@launch
            val cur = pendingConfig ?: cfg
            savePrefs(cur)
            buildSettingsPage(cur)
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

    private fun buildSettingsPage(cfg: Keeper.Config) {
        settingsBox.removeAllViews()
        var cur = cfg
        fun persist() {
            val snapshot = cur
            savePrefs(snapshot)
            pendingConfig = snapshot
            // 连续拨动开关/选时间时合并写盘，避免连发多次 su 与 Toast
            persistJob?.cancel()
            persistJob = scope.launch {
                delay(400)
                val c = pendingConfig ?: return@launch
                val r = withContext(Dispatchers.IO) { Keeper.saveConfig(this@MainActivity, c) }
                if (pendingConfig === c) pendingConfig = null
                Toast.makeText(this@MainActivity,
                    if (r.code == 0) "已保存" else "保存失败，需要 root", Toast.LENGTH_SHORT).show()
            }
        }
        fun hint(s: String) = text(13f, pal.textSecondary).apply {
            text = s
            setPadding(0, px(4), 0, px(10))
            setLineSpacing(px(2).toFloat(), 1f)
        }
        fun switchRow(label: String, checked: Boolean, onChange: (Boolean) -> Unit) =
            Switch(this@MainActivity).apply {
                text = label
                textSize = 15f
                isChecked = checked
                setOnCheckedChangeListener { _, on -> onChange(on) }
            }

        val startBtn = pill(cur.quietStart, pal.textPrimary, pal.neutral) {}
        val endBtn = pill(cur.quietEnd, pal.textPrimary, pal.neutral) {}
        startBtn.setOnClickListener {
            pickTime(cur.quietStart) { v -> cur = cur.copy(quietStart = v); startBtn.text = v; persist() }
        }
        endBtn.setOnClickListener {
            pickTime(cur.quietEnd) { v -> cur = cur.copy(quietEnd = v); endBtn.text = v; persist() }
        }

        val sc = card(settingsBox)
        header(sc, "守护进程设置")
        sc.addView(switchRow("免检测时段", cur.quietEnabled) { cur = cur.copy(quietEnabled = it); persist() })
        sc.addView(LinearLayout(this@MainActivity).apply {
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, px(6), 0, px(6))
            addView(text(14f, pal.textPrimary).apply { text = "起始" })
            addView(startBtn, LinearLayout.LayoutParams(-2, -2).apply { marginStart = px(8); marginEnd = px(18) })
            addView(text(14f, pal.textPrimary).apply { text = "结束" })
            addView(endBtn, LinearLayout.LayoutParams(-2, -2).apply { marginStart = px(8) })
        })
        sc.addView(hint("时段内守护程序完全不检测；起止时间跨零点（如 23:00 到 07:00）同样生效。"))
        sc.addView(switchRow("自动识别夜间省电", cur.nightAutoEnabled) { cur = cur.copy(nightAutoEnabled = it); persist() })
        sc.addView(hint(if (Status.of(last?.optJSONObject("status")).nightCalibrated)
            "系统进入夜间省电时不检测；普通省电模式仍正常检测" else "未标定，暂不可用"))
        sc.addView(switchRow("联网受限时间隔自动拉长", cur.backoffEnabled) { cur = cur.copy(backoffEnabled = it); persist() })
        sc.addView(hint("受限时间隔按 3→6→12→24→48→60 分钟逐级拉长，并改走轻量探测；恢复后自动回到 3 分钟。"))
        sc.addView(switchRow("取得 root 后自动启动守护进程", prefs.getBoolean(MonitorService.KEY_AUTOSTART, true)) {
            prefs.edit().putBoolean(MonitorService.KEY_AUTOSTART, it).apply()
        })
        sc.addView(hint("开机后 App 在后台每分钟（亮屏时）探测一次 root，拿到后若守护进程没在运行就自动启动。\n在主页点「停止」后，本次开机内不再自动启动。"))

        val ab = card(settingsBox)
        header(ab, "关于")
        val ver = try { packageManager.getPackageInfo(packageName, 0).versionName } catch (e: Exception) { "?" }
        ab.addView(LinearLayout(this@MainActivity).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            addView(ImageView(this@MainActivity).apply {
                setImageDrawable(packageManager.getApplicationIcon(applicationInfo))
            }, LinearLayout.LayoutParams(px(44), px(44)).apply { marginEnd = px(12) })
            addView(LinearLayout(this@MainActivity).apply {
                orientation = LinearLayout.VERTICAL
                addView(text(17f, pal.textPrimary, true).apply { text = "FCM 监控" })
                addView(text(12f, pal.textSecondary).apply { text = "版本 $ver" })
            })
        })
        ab.addView(text(14f, pal.textPrimary).apply {
            text = ABOUT
            setLineSpacing(px(3).toFloat(), 1f)
            setPadding(0, px(12), 0, 0)
        })
        ab.addView(text(14f, pal.textPrimary).apply {
            text = "项目开发：Sl11p <renzhengfei@msn.com>"
            setTextIsSelectable(true)
            setPadding(0, px(14), 0, 0)
        })
    }

    private fun buildDetailText(s: JSONObject): String {
        val now = s.optLong("time")
        val g = s.optJSONObject("gcm") ?: JSONObject()
        val sam = s.optJSONObject("samsung") ?: JSONObject()
        val st = s.optJSONObject("status")
        return buildString {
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
        }.trim()
    }

    private fun runAction(label: String, block: () -> Keeper.Result) {
        detail.text = "$label…"
        scope.launch {
            val r = withContext(Dispatchers.IO) { block() }
            if (r.code != 0) AlertDialog.Builder(this@MainActivity).setTitle("$label 失败")
                .setMessage(r.out.ifEmpty { "退出码 ${r.code}" }).setPositiveButton("好", null).show()
            delay(1500)
            forceHistory = true
            refreshSignal.trySend(Unit)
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
        private const val HISTORY_REFRESH_MS = 60_000L
        private const val RECENT_MAX = 50
        private const val RECENT_PAGE_SIZE = 5
        private const val ABOUT = "让国行三星手机在不开代理的情况下也能及时收到 Google 推送（FCM）。\n\n" +
            "三星国行系统在「没充电且访问不了 Google」时会切断 Google Play 服务的联网，" +
            "推送因此中断或积压。本应用内置一个 root 守护程序：每 3 分钟检查一次，" +
            "发现被拦截就放开；替 Google Play 服务发心跳，连接假在线时强制重连；" +
            "必要时自动换一个能直连的推送服务器地址。\n\n" +
            "应用本身负责显示状态和图表、启动或停止守护程序；取得 root 后会自动拉起守护程序。" +
            "应用被杀后台不影响保活。重启手机后需要重新取得 root。"
    }
}
