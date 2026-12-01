package com.gao.fcmmonitor

import android.content.Context
import org.json.JSONObject
import java.io.File
import java.util.concurrent.TimeUnit

/** 与手机上的 fcm-keeper 守护程序交互；所有调用都会阻塞，必须在后台线程执行。 */
object Keeper {
    private const val DIR = "/data/adb/fcm-keeper"
    private const val BIN = "$DIR/fcm-keeper-run"

    data class Result(val code: Int, val out: String)

    // -M：在全局挂载命名空间执行，守护进程改 hosts 才能对所有 App 生效
    private fun su(cmd: String, timeoutSec: Long = 40): Result = try {
        val p = ProcessBuilder("su", "-M", "-c", cmd).redirectErrorStream(true).start()
        val out = StringBuilder()
        val reader = Thread { out.append(p.inputStream.bufferedReader().readText()) }.apply { start() }
        if (!p.waitFor(timeoutSec, TimeUnit.SECONDS)) {
            p.destroyForcibly()
            Result(-2, "超时")
        } else {
            reader.join(2000)
            Result(p.exitValue(), out.toString().trim())
        }
    } catch (e: Exception) {
        Result(-1, e.message ?: "无法执行 su")
    }

    fun hasRoot(): Boolean = su("id -u", 10).let { it.code == 0 && it.out.lines().lastOrNull() == "0" }

    /** 返回监控快照；root 不可用或守护程序未安装时返回 null 和原因。 */
    fun snapshot(): Pair<JSONObject?, String> {
        val r = su("$BIN snapshot")
        if (r.code != 0) return null to r.out.ifEmpty { "退出码 ${r.code}" }
        val line = r.out.lines().lastOrNull { it.startsWith("{") } ?: return null to "输出不是 JSON"
        return try { JSONObject(line) to "" } catch (e: Exception) { null to "JSON 解析失败" }
    }

    private val ASSETS = listOf("fcm-keeper", "start.sh", "stop.sh")

    /**
     * 把 APK 内置的守护程序释放到 /data/adb/fcm-keeper 并启动。
     * 运行中的版本与内置版本不同时，先停止再替换（App 升级即守护程序升级）。
     */
    fun start(ctx: Context): Result {
        val stage = File(ctx.filesDir, "bin").apply { mkdirs() }
        try {
            for (name in ASSETS) {
                ctx.assets.open(name).use { input ->
                    File(stage, name).outputStream().use { input.copyTo(it) }
                }
            }
        } catch (e: Exception) {
            return Result(-1, "释放内置守护程序失败：${e.message}")
        }
        val src = stage.absolutePath
        val script = """
            set -e
            mkdir -p $DIR
            cp $src/start.sh $src/stop.sh $DIR/ && chmod 755 $DIR/start.sh $DIR/stop.sh
            if ! cmp -s $src/fcm-keeper $BIN; then
              sh $DIR/stop.sh >/dev/null 2>&1 || true
              cp $src/fcm-keeper $BIN.new && chmod 755 $BIN.new && mv -f $BIN.new $BIN
              echo "已更新守护程序 ${'$'}($BIN version)"
            fi
            sh $DIR/start.sh
        """.trimIndent()
        return su(script, 60)
    }

    fun stop(): Result = su("sh $DIR/stop.sh")
    fun checkNow(): Result = su("$BIN samsung fix; $BIN fw-ensure", 60)
    fun log(lines: Int = 200): String = su("tail -n $lines $DIR/events.log").out
}
