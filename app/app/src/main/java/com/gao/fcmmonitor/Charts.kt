package com.gao.fcmmonitor

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Canvas
import android.graphics.DashPathEffect
import android.graphics.Paint
import android.graphics.RectF
import android.view.MotionEvent
import android.view.View
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min
import kotlin.math.sqrt

private val HM = SimpleDateFormat("HH:mm", Locale.getDefault())
fun hm(t: Long): String = HM.format(Date(t * 1000))

data class PushPt(val t: Long, val pkg: String, val delay: Double, val dropped: Boolean)
data class Sample(val t: Long, val connected: Boolean, val vpn: Boolean, val limit: Boolean, val gmsOk: Boolean)

/** 两个图共用的时间轴：横轴固定为 [from, to]，每 6 小时一个刻度。 */
abstract class TimeChart(ctx: Context, protected val pal: Palette) : View(ctx) {
    protected val dp = resources.displayMetrics.density
    var from = 0L
    var to = 0L
    var onPick: ((String?) -> Unit)? = null

    protected val axisText = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = pal.textSecondary; textSize = 11 * dp
    }
    protected val gridPaint = Paint().apply { color = pal.grid; strokeWidth = 1 * dp }

    protected val padL get() = 34 * dp
    protected val padR get() = 8 * dp

    protected fun x(t: Long): Float {
        val span = max(1L, to - from)
        return padL + (width - padL - padR) * ((t - from).toFloat() / span)
    }

    protected fun tAt(px: Float): Long {
        val span = max(1L, to - from)
        return from + (((px - padL) / (width - padL - padR)) * span).toLong()
    }

    protected fun drawTimeAxis(c: Canvas, y: Float) {
        // 刻度对齐整点，每 6 小时一个
        val step = 6 * 3600L
        val tz = java.util.TimeZone.getDefault().getOffset(to * 1000) / 1000
        var t = ((from + tz) / step + 1) * step - tz
        axisText.textAlign = Paint.Align.CENTER
        while (t < to) {
            val px = x(t)
            c.drawLine(px, y, px, y + 3 * dp, gridPaint)
            c.drawText(hm(t), px, y + 15 * dp, axisText)
            t += step
        }
        axisText.textAlign = Paint.Align.RIGHT
        c.drawText("现在", width - padR, y + 15 * dp, axisText)
    }

    private var downX = 0f
    private var downY = 0f
    private var dragging = false

    // 竖向滑动交给外层 ScrollView 滚动页面；点按或横向拖动才由图表处理
    @SuppressLint("ClickableViewAccessibility")
    override fun onTouchEvent(e: MotionEvent): Boolean {
        when (e.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                downX = e.x; downY = e.y; dragging = false
            }
            MotionEvent.ACTION_MOVE -> {
                val dx = abs(e.x - downX); val dy = abs(e.y - downY)
                if (!dragging && dx > 8 * dp && dx > dy) {
                    dragging = true
                    parent.requestDisallowInterceptTouchEvent(true)
                }
                if (dragging) onPick?.invoke(describe(e.x, e.y))
            }
            MotionEvent.ACTION_UP -> {
                if (!dragging && abs(e.x - downX) < 8 * dp && abs(e.y - downY) < 8 * dp) {
                    onPick?.invoke(describe(e.x, e.y))
                }
                dragging = false
                parent.requestDisallowInterceptTouchEvent(false)
            }
            MotionEvent.ACTION_CANCEL -> {
                dragging = false
                parent.requestDisallowInterceptTouchEvent(false)
            }
        }
        return true
    }

    abstract fun describe(px: Float, py: Float): String?
}

/** 推送延迟散点图：纵轴开方刻度（让 0~5 秒和几分钟都看得清），超过 60 秒的点用警示红。 */
class DelayChart(ctx: Context, pal: Palette, private val nameOf: (String) -> String) : TimeChart(ctx, pal) {
    var points: List<PushPt> = emptyList()
        set(v) {
            field = v
            // 刷新后在新数据里重新定位选中点；点已被移出窗口时才清空高亮
            picked = picked?.let { old -> v.firstOrNull { it.t == old.t && it.pkg == old.pkg } }
            invalidate()
        }
    private var picked: PushPt? = null

    private val dot = Paint(Paint.ANTI_ALIAS_FLAG)
    private val ring = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.STROKE; strokeWidth = 2 * dp }
    private val threshold = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = pal.textSecondary; strokeWidth = 1 * dp; style = Paint.Style.STROKE
        pathEffect = DashPathEffect(floatArrayOf(4 * dp, 4 * dp), 0f)
    }

    private val top = 8f
    private fun maxY() = max(60.0, points.maxOfOrNull { it.delay } ?: 0.0)
    private fun plotH() = height - 24 * dp - top * dp
    private fun y(d: Double): Float {
        val r = sqrt(min(d, maxY()) / maxY()).toFloat()
        return top * dp + plotH() * (1 - r)
    }

    override fun onMeasure(w: Int, h: Int) {
        setMeasuredDimension(MeasureSpec.getSize(w), (150 * dp).toInt())
    }

    override fun onDraw(c: Canvas) {
        val base = top * dp + plotH()
        // 横向刻度线：0、5 秒、60 秒，以及最大值所在的整分钟
        val ticks = mutableListOf(0.0, 5.0, 60.0)
        if (maxY() >= 120) ticks += (maxY() / 60).toInt() * 60.0
        axisText.textAlign = Paint.Align.RIGHT
        for (v in ticks.distinct()) {
            val yy = y(v)
            if (v == 60.0) c.drawLine(padL, yy, width - padR, yy, threshold)
            else c.drawLine(padL, yy, width - padR, yy, gridPaint)
            val label = if (v >= 60) "${(v / 60).toInt()}分" else "${v.toInt()}秒"
            c.drawText(label, padL - 6 * dp, yy + 4 * dp, axisText)
        }
        drawTimeAxis(c, base)

        val r = 4 * dp
        // 先画正常点，再画超时点，保证红点不被盖住；点外围留 2dp 表面色描边防止重叠糊成一片
        for (pass in 0..1) for (p in points) {
            val late = p.delay > 60 || p.dropped
            if ((pass == 1) != late) continue
            dot.color = if (late) pal.critical else pal.series
            ring.color = pal.surface
            val cx = x(p.t); val cy = y(p.delay)
            c.drawCircle(cx, cy, r + 1 * dp, ring)
            c.drawCircle(cx, cy, r, dot)
        }
        picked?.let {
            ring.color = pal.textPrimary
            c.drawCircle(x(it.t), y(it.delay), r + 4 * dp, ring)
        }
    }

    override fun describe(px: Float, py: Float): String? {
        val p = points.minByOrNull { abs(x(it.t) - px) + abs(y(it.delay) - py) * 0.5f }
        picked = p?.takeIf { abs(x(it.t) - px) < 24 * dp }
        invalidate()
        return picked?.let {
            val d = if (it.dropped) "被丢弃（应用已停止）" else if (it.delay < 1) "${it.delay} 秒" else "${it.delay.toInt()} 秒"
            "${hm(it.t)}  ${nameOf(it.pkg)}  延迟 $d"
        }
    }
}

/** 连接时间带：一行 FCM 连接状态，一行三星拦截状态。采样间隔超过 10 分钟视为无数据。 */
class TimelineChart(ctx: Context, pal: Palette) : TimeChart(ctx, pal) {
    var samples: List<Sample> = emptyList()
        set(v) { field = v; invalidate() }
    var closes: List<Long> = emptyList()

    private val fill = Paint()
    private val tick = Paint().apply { strokeWidth = 2 * dp }
    private val label = Paint(Paint.ANTI_ALIAS_FLAG).apply { textSize = 12 * dp }
    private val bandH get() = 18 * dp
    private val gap get() = 10 * dp
    private val row1 get() = 4 * dp
    private val row2 get() = row1 + bandH + gap

    override fun onMeasure(w: Int, h: Int) {
        setMeasuredDimension(MeasureSpec.getSize(w), (4 + 18 * 2 + 10 + 26).toInt().let { (it * dp).toInt() })
    }

    private fun connColor(s: Sample) = if (s.connected) pal.good else pal.critical
    private fun samColor(s: Sample) = when {
        !s.limit -> pal.neutral
        s.gmsOk -> pal.warning
        else -> pal.critical
    }

    private fun drawBand(c: Canvas, top: Float, color: (Sample) -> Int) {
        val rect = RectF(padL, top, width - padR, top + bandH)
        fill.color = pal.neutral
        c.drawRoundRect(rect, 4 * dp, 4 * dp, fill)
        for (i in samples.indices) {
            val s = samples[i]
            val end = if (i + 1 < samples.size) samples[i + 1].t else to
            val e = min(end, s.t + 600)
            if (e <= from) continue
            fill.color = color(s)
            c.drawRect(max(x(s.t), padL), top, min(x(e), width - padR), top + bandH, fill)
        }
    }

    override fun onDraw(c: Canvas) {
        label.color = pal.textSecondary
        label.textAlign = Paint.Align.LEFT
        c.drawText("连接", 0f, row1 + bandH * 0.72f, label)
        c.drawText("三星", 0f, row2 + bandH * 0.72f, label)
        drawBand(c, row1, ::connColor)
        drawBand(c, row2, ::samColor)
        // 断开事件画成连接带上的短竖线（表面色），即使很快重连也看得到
        tick.color = pal.surface
        for (t in closes) if (t in from..to) c.drawLine(x(t), row1, x(t), row1 + bandH, tick)
        drawTimeAxis(c, row2 + bandH)
    }

    override fun describe(px: Float, py: Float): String? {
        val t = tAt(px)
        val s = samples.lastOrNull { it.t <= t } ?: return "${hm(t)}  无数据"
        if (t - s.t > 600) return "${hm(t)}  无数据（守护进程未运行或手机关机）"
        val conn = if (s.connected) "FCM 已连接" + if (s.vpn) "（代理）" else "（直连）" else "FCM 未连接"
        val sam = when {
            !s.limit -> "三星未拦截"
            s.gmsOk -> "三星拦截中，已放开"
            else -> "三星拦截中，GMS 被断网"
        }
        val n = closes.count { abs(it - t) < 900 }
        return "${hm(t)}  $conn · $sam" + if (n > 0) " · 前后 15 分钟断开 $n 次" else ""
    }
}
