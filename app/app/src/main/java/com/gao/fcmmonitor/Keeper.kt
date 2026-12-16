package com.gao.fcmmonitor

import android.content.Context
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.concurrent.TimeUnit

/** 与手机上的 fcm-keeper 守护程序交互；所有调用都会阻塞，必须在后台线程执行。 */
object Keeper {
    private const val DIR = "/data/adb/fcm-keeper"
    private const val BIN = "$DIR/fcm-keeper-run"
    private const val CONFIG = "$DIR/config.json"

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

    private fun parseJson(r: Result): Pair<JSONObject?, String> {
        if (r.code != 0) return null to r.out.ifEmpty { "退出码 ${r.code}" }
        val line = r.out.lines().lastOrNull { it.startsWith("{") } ?: return null to "输出不是 JSON"
        return try { JSONObject(line) to "" } catch (e: Exception) { null to "JSON 解析失败" }
    }

    /** 完整快照（含历史、端口规则、事件）；root 不可用或守护程序未安装时返回 null 和原因。 */
    fun snapshot(): Pair<JSONObject?, String> = parseJson(su("$BIN snapshot"))

    /** 轻量快照：只含首页状态字段，跳过历史大数组与 iptables 计数。 */
    fun snapshotLight(): Pair<JSONObject?, String> = parseJson(su("$BIN snapshot light"))

    /** 24 小时历史（图表用），按需单独获取。 */
    fun history(): Pair<JSONObject?, String> = parseJson(su("$BIN history"))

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

    /** 守护程序的检测节奏设置；App 总是写全量字段。 */
    data class Config(
        val quietEnabled: Boolean = false,
        val quietStart: String = "23:00",
        val quietEnd: String = "07:00",
        val nightAutoEnabled: Boolean = false,
        val backoffEnabled: Boolean = true,
        val backoffMaxMin: Int = 60,
        val idlePollMin: Int = 30,
    )

    private val cfgLock = Mutex()

    private fun validTime(s: String) = Regex("""^([01]\d|2[0-3]):[0-5]\d$""").matches(s)

    /** 读取 config.json；第二个返回值表示是否读到有效配置，失败时返回默认值。 */
    fun readConfig(): Pair<Config, Boolean> {
        val r = su("cat $CONFIG", 10)
        if (r.code != 0) return Config() to false
        return try {
            val o = JSONObject(r.out)
            if (o.optInt("v") != 1) return Config() to false
            val start = o.optString("quiet_start")
            val end = o.optString("quiet_end")
            Config(
                quietEnabled = o.optBoolean("quiet_enabled"),
                quietStart = if (validTime(start)) start else Config().quietStart,
                quietEnd = if (validTime(end)) end else Config().quietEnd,
                nightAutoEnabled = o.optBoolean("night_auto_enabled"),
                backoffEnabled = o.optBoolean("backoff_enabled", true),
                backoffMaxMin = o.optInt("backoff_max_min", 60),
                idlePollMin = o.optInt("idle_poll_min", 30),
            ) to true
        } catch (e: Exception) {
            Config() to false
        }
    }

    /**
     * 保存设置：先写 App 私有目录，再用同目录 tmp + mv 原子替换到 /data/adb/fcm-keeper/config.json。
     * night_keys 是标定数据，App 不改它：读出文件里已有的数组原样写回。
     */
    suspend fun saveConfig(ctx: Context, c: Config): Result = cfgLock.withLock {
        val raw = su("cat $CONFIG", 10)
        val keys = try { JSONObject(raw.out).optJSONArray("night_keys") ?: JSONArray() } catch (e: Exception) { JSONArray() }
        val json = JSONObject().apply {
            put("v", 1)
            put("quiet_enabled", c.quietEnabled)
            put("quiet_start", c.quietStart)
            put("quiet_end", c.quietEnd)
            put("night_auto_enabled", c.nightAutoEnabled)
            put("night_keys", keys)
            put("backoff_enabled", c.backoffEnabled)
            put("backoff_max_min", c.backoffMaxMin)
            put("idle_poll_min", c.idlePollMin)
        }
        val src = File(ctx.filesDir, "config.json")
        try {
            src.writeText(json.toString())
        } catch (e: Exception) {
            return@withLock Result(-1, "写入配置失败：${e.message}")
        }
        su("cat ${src.absolutePath} > $CONFIG.tmp && mv -f $CONFIG.tmp $CONFIG")
    }
}
