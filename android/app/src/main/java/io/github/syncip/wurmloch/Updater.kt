package io.github.syncip.wurmloch

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.Request
import org.json.JSONObject
import java.io.File

data class AppUpdate(val tag: String, val apkUrl: String, val apkSize: Long, val notes: String)

/** Checks GitHub Releases for a newer APK and hands it to the system installer. */
object Updater {
    private const val API = "https://api.github.com/repos/syncip/wurmloch/releases/latest"
    private const val APK = "Wurmloch-android.apk"
    private const val INTERVAL_MS = 6 * 60 * 60 * 1000L

    private fun parse(v: String): IntArray? {
        val core = v.trim().removePrefix("v").substringBefore('-').substringBefore('+')
        val p = core.split('.')
        if (p.size != 3) return null
        return IntArray(3) { p[it].toIntOrNull() ?: return null }
    }

    fun isNewer(a: String, b: String): Boolean {
        val x = parse(a) ?: return false
        val y = parse(b) ?: return false
        for (i in 0..2) if (x[i] != y[i]) return x[i] > y[i]
        return b.contains('-') && !a.contains('-')
    }

    val isDevBuild get() = BuildConfig.VERSION_NAME.contains("dev")

    /** Returns an update if one exists. Without [force] it checks at most every 6 hours. */
    suspend fun check(context: Context, force: Boolean = false): AppUpdate? {
        val prefs = Prefs(context)
        if (isDevBuild) return null
        if (!force) {
            if (!prefs.autoUpdateCheck) return null
            if (System.currentTimeMillis() - prefs.lastUpdateCheck < INTERVAL_MS) return prefs.cachedUpdate
        }
        val body = withContext(Dispatchers.IO) {
            Api.shared.newCall(
                Request.Builder().url(API).header("Accept", "application/vnd.github+json").header("User-Agent", "wurmloch-android").build(),
            ).execute().use { r ->
                if (!r.isSuccessful) throw ApiException(r.code, "Update-Prüfung fehlgeschlagen (HTTP ${r.code})")
                r.body?.string() ?: ""
            }
        }
        prefs.lastUpdateCheck = System.currentTimeMillis()
        val o = JSONObject(body)
        val tag = o.getString("tag_name")
        val assets = o.getJSONArray("assets")
        var url: String? = null
        var size = 0L
        for (i in 0 until assets.length()) {
            val a = assets.getJSONObject(i)
            if (a.getString("name") == APK) {
                url = a.getString("browser_download_url")
                size = a.optLong("size")
            }
        }
        val update = if (url != null && isNewer(tag, BuildConfig.VERSION_NAME)) {
            AppUpdate(tag, url, size, o.optString("body").take(1500))
        } else null
        prefs.cachedUpdate = update
        return update
    }

    /** Downloads the APK into the app cache. */
    suspend fun download(context: Context, u: AppUpdate, progress: (Float) -> Unit): File = withContext(Dispatchers.IO) {
        val dir = File(context.cacheDir, "updates").apply { mkdirs() }
        dir.listFiles()?.forEach { it.delete() }
        val file = File(dir, "Wurmloch-${u.tag}.apk")
        Api.shared.newCall(Request.Builder().url(u.apkUrl).header("User-Agent", "wurmloch-android").build()).execute().use { r ->
            if (!r.isSuccessful) throw ApiException(r.code, "Download fehlgeschlagen (HTTP ${r.code})")
            val total = r.body!!.contentLength().takeIf { it > 0 } ?: u.apkSize
            r.body!!.byteStream().use { input ->
                file.outputStream().use { out ->
                    val buf = ByteArray(64 * 1024)
                    var got = 0L
                    while (true) {
                        val n = input.read(buf)
                        if (n < 0) break
                        out.write(buf, 0, n)
                        got += n
                        if (total > 0) progress(got.toFloat() / total)
                    }
                }
            }
        }
        file
    }

    /** Android must allow this app to install packages; otherwise open that setting. */
    fun canInstall(context: Context) =
        Build.VERSION.SDK_INT < 26 || context.packageManager.canRequestPackageInstalls()

    fun openInstallPermission(context: Context) {
        context.startActivity(
            Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${context.packageName}"))
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        )
    }

    fun install(context: Context, apk: File) {
        val uri = FileProvider.getUriForFile(context, "${context.packageName}.files", apk)
        context.startActivity(
            Intent(Intent.ACTION_VIEW)
                .setDataAndType(uri, "application/vnd.android.package-archive")
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK),
        )
    }
}
