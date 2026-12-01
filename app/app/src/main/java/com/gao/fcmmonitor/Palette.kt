package com.gao.fcmmonitor

import android.content.Context
import android.content.res.Configuration

/** 颜色取自 dataviz 参考调色板：状态色固定不随主题变，深浅色各有自己的表面与文字色。 */
class Palette(ctx: Context) {
    val dark = (ctx.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK) ==
        Configuration.UI_MODE_NIGHT_YES

    val page = if (dark) 0xFF111110.toInt() else 0xFFF3F2EF.toInt()
    val surface = if (dark) 0xFF1A1A19.toInt() else 0xFFFCFCFB.toInt()
    val textPrimary = if (dark) 0xFFF0EFEC.toInt() else 0xFF0B0B0B.toInt()
    val textSecondary = if (dark) 0xFFC3C2B7.toInt() else 0xFF52514E.toInt()
    val grid = if (dark) 0x26F0EFEC else 0x1A0B0B0B
    val neutral = if (dark) 0xFF383835.toInt() else 0xFFE4E3DF.toInt()
    val series = if (dark) 0xFF3987E5.toInt() else 0xFF2A78D6.toInt()

    val good = 0xFF0CA30C.toInt()
    val warning = 0xFFFAB219.toInt()
    val critical = 0xFFD03B3B.toInt()

    fun level(l: Level) = when (l) {
        Level.OK -> good
        Level.WARN -> warning
        Level.BAD -> critical
    }
}
