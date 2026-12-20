package io.github.syncip.hop

import android.content.Context
import android.net.Uri
import android.os.Build
import android.provider.OpenableColumns
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okio.BufferedSink
import okio.source
import org.json.JSONArray
import org.json.JSONObject
import java.net.URLEncoder
import java.time.Instant
import java.util.UUID
import java.util.concurrent.TimeUnit

class Prefs(context: Context) {
    // file name kept from the Wurmloch days so existing settings survive updates
    private val sp = context.getSharedPreferences("wurmloch", Context.MODE_PRIVATE)

    var server: String
        get() = sp.getString("server", "") ?: ""
        set(v) = sp.edit().putString("server", v).apply()
    var key: String
        get() = sp.getString("key", "") ?: ""
        set(v) = sp.edit().putString("key", v).apply()
    var deviceName: String
        get() = sp.getString("device_name", null) ?: "${Build.MANUFACTURER.replaceFirstChar { it.uppercase() }} ${Build.MODEL}".trim()
        set(v) = sp.edit().putString("device_name", v).apply()
    val deviceId: String
        get() = sp.getString("device_id", null) ?: ("android-" + UUID.randomUUID().toString().replace("-", "").take(18)).also {
            sp.edit().putString("device_id", it).apply()
        }
    var backgroundSync: Boolean
        get() = sp.getBoolean("bg_sync", false)
        set(v) = sp.edit().putBoolean("bg_sync", v).apply()
    var maskSecrets: Boolean
        get() = sp.getBoolean("mask_secrets", true)
        set(v) = sp.edit().putBoolean("mask_secrets", v).apply()

    var autoCopy: Boolean
        get() = sp.getBoolean("auto_copy", true)
        set(v) = sp.edit().putBoolean("auto_copy", v).apply()

    var autoUpdateCheck: Boolean
        get() = sp.getBoolean("auto_update", true)
        set(v) = sp.edit().putBoolean("auto_update", v).apply()
    var lastUpdateCheck: Long
        get() = sp.getLong("update_checked", 0L)
        set(v) = sp.edit().putLong("update_checked", v).apply()
    var cachedUpdate: AppUpdate?
        get() = sp.getString("update", null)?.let {
            runCatching { JSONObject(it).run { AppUpdate(getString("tag"), getString("url"), optLong("size"), optString("notes")) } }.getOrNull()
        }?.takeIf { Updater.isNewer(it.tag, BuildConfig.VERSION_NAME) }
        set(v) = sp.edit().putString(
            "update",
            v?.let { JSONObject().put("tag", it.tag).put("url", it.apkUrl).put("size", it.apkSize).put("notes", it.notes).toString() },
        ).apply()

    var notifiedUpdate: String
        get() = sp.getString("update_notified", "") ?: ""
        set(v) = sp.edit().putString("update_notified", v).apply()

    val configured get() = server.isNotBlank() && key.isNotBlank()

    fun clear() = sp.edit().remove("server").remove("key").putBoolean("bg_sync", false).apply()
}

data class Item(
    val id: String,
    val kind: String,
    val text: String,
    val fileName: String,
    val mime: String,
    val size: Long,
    val created: Instant,
    val expires: Instant,
    val deviceId: String,
    val deviceName: String,
    val downloadUrl: String,
    val shareUrl: String = "",
    val never: Boolean = false,
    val edited: Boolean = false,
) {
    val isText get() = kind == "text"
    val isVideo get() = !isText && mime.startsWith("video/")
    val isAudio get() = !isText && mime.startsWith("audio/")

    companion object {
        fun from(o: JSONObject) = Item(
            id = o.getString("id"),
            kind = o.getString("kind"),
            text = o.optString("text"),
            fileName = o.optString("file_name"),
            mime = o.optString("mime"),
            size = o.optLong("size"),
            created = Instant.parse(o.getString("created")),
            expires = Instant.parse(o.getString("expires")),
            deviceId = o.optString("device_id"),
            deviceName = o.optString("device_name"),
            downloadUrl = o.optString("download_url"),
            shareUrl = o.optString("share_url"),
            never = o.optBoolean("never"),
            edited = o.optString("edited").isNotBlank(),
        )
    }
}

data class Device(
    val id: String,
    val name: String,
    val platform: String,
    val lastSeen: Instant,
    val firstSeen: Instant,
    val online: Boolean,
) {
    companion object {
        fun from(o: JSONObject) = Device(
            id = o.getString("id"),
            name = o.optString("name"),
            platform = o.optString("platform"),
            lastSeen = Instant.parse(o.getString("last_seen")),
            firstSeen = Instant.parse(o.getString("first_seen")),
            online = o.optBoolean("online"),
        )

        fun list(a: JSONArray?) = (0 until (a?.length() ?: 0)).map { from(a!!.getJSONObject(it)) }
    }
}

data class Me(val userName: String, val admin: Boolean, val maxFile: Long, val serverVersion: String)

class ApiException(val status: Int, message: String) : Exception(message)

class Api(private val context: Context, val prefs: Prefs = Prefs(context)) {

    val http: OkHttpClient = shared

    companion object {
        val shared: OkHttpClient = OkHttpClient.Builder()
            .connectTimeout(15, TimeUnit.SECONDS)
            .readTimeout(60, TimeUnit.SECONDS)
            .writeTimeout(0, TimeUnit.SECONDS)
            .pingInterval(30, TimeUnit.SECONDS)
            .build()

        fun normalizeServer(input: String): String {
            var s = input.trim()
            if (s.isEmpty()) throw IllegalArgumentException("Server-Adresse fehlt")
            if (!s.contains("://")) s = "https://$s"
            val u = s.toHttpUrl()
            return u.toString().trimEnd('/')
        }

        /** Parses hop://pair?server=...&key=... (and the older wurmloch://pair links) */
        fun parsePairLink(link: String): Pair<String, String>? {
            val uri = Uri.parse(link.trim())
            if (uri.scheme != "hop" && uri.scheme != "wurmloch") return null
            val server = uri.getQueryParameter("server") ?: return null
            val key = uri.getQueryParameter("key") ?: return null
            return normalizeServer(server) to key.trim().lowercase()
        }
    }

    private fun req(path: String, server: String = prefs.server, key: String = prefs.key): Request.Builder =
        Request.Builder()
            .url(server + path)
            .header("Authorization", "Bearer $key")
            .header("X-Device-Id", prefs.deviceId)
            .header("X-Device-Name", URLEncoder.encode(prefs.deviceName, "UTF-8"))
            .header("X-Device-Platform", "android")

    private suspend fun exec(r: Request): String = withContext(Dispatchers.IO) {
        try {
            http.newCall(r).execute().use { resp ->
                val body = resp.body?.string() ?: ""
                if (!resp.isSuccessful) {
                    val msg = runCatching { JSONObject(body).getString("error") }.getOrNull() ?: "HTTP ${resp.code}"
                    throw ApiException(resp.code, msg)
                }
                body
            }
        } catch (e: ApiException) {
            throw e
        } catch (e: Exception) {
            throw ApiException(0, "Server nicht erreichbar: ${e.message}")
        }
    }

    suspend fun me(server: String = prefs.server, key: String = prefs.key): Me {
        val o = JSONObject(exec(req("/api/v1/me", server, key).get().build()))
        val u = o.getJSONObject("user")
        val s = o.getJSONObject("server")
        return Me(u.getString("name"), u.optBoolean("admin"), s.optLong("max_file"), s.optString("version"))
    }

    suspend fun items(): List<Item> {
        val a = JSONObject(exec(req("/api/v1/items").get().build())).getJSONArray("items")
        return (0 until a.length()).map { Item.from(a.getJSONObject(it)) }
    }

    suspend fun devices(): List<Device> =
        Device.list(JSONObject(exec(req("/api/v1/devices").get().build())).optJSONArray("devices"))

    suspend fun renameSelf(): List<Device> =
        Device.list(JSONObject(exec(req("/api/v1/devices/self").patch("{}".toRequestBody(JSON)).build())).optJSONArray("devices"))

    suspend fun sendText(text: String): Item {
        val body = JSONObject().put("text", text).toString().toRequestBody(JSON)
        return Item.from(JSONObject(exec(req("/api/v1/items/text").post(body).build())))
    }

    suspend fun sendUri(uri: Uri, onProgress: (Long, Long) -> Unit = { _, _ -> }): Item {
        val cr = context.contentResolver
        var name = "datei"
        var size = -1L
        cr.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { c ->
            if (c.moveToFirst()) {
                c.getString(0)?.let { name = it }
                if (!c.isNull(1)) size = c.getLong(1)
            }
        }
        val mime = cr.getType(uri) ?: "application/octet-stream"
        val body = object : RequestBody() {
            override fun contentType() = mime.toMediaTypeOrNull()
            override fun contentLength() = size
            override fun writeTo(sink: BufferedSink) {
                cr.openInputStream(uri)?.use { input ->
                    val src = input.source()
                    var sent = 0L
                    while (true) {
                        val n = src.read(sink.buffer, 64 * 1024)
                        if (n == -1L) break
                        sent += n
                        sink.emitCompleteSegments()
                        onProgress(sent, size)
                    }
                } ?: throw IllegalStateException("Datei kann nicht gelesen werden")
            }
        }
        val path = "/api/v1/items/file?name=" + URLEncoder.encode(name, "UTF-8").replace("+", "%20")
        return Item.from(JSONObject(exec(req(path).post(body).build())))
    }

    /** PATCH an item: {"text"}, {"file_name"} or {"ttl"}. */
    suspend fun updateItem(id: String, change: JSONObject): Item =
        Item.from(JSONObject(exec(req("/api/v1/items/$id").patch(change.toString().toRequestBody(JSON)).build())))

    suspend fun share(id: String): Item =
        Item.from(JSONObject(exec(req("/api/v1/items/$id/share").post("".toRequestBody(JSON)).build())))

    suspend fun unshare(id: String): Item =
        Item.from(JSONObject(exec(req("/api/v1/items/$id/share").delete().build())))

    /** Title/image of a web page, fetched by the server; null if there is none. */
    suspend fun preview(url: String): LinkPreview? = runCatching {
        val o = JSONObject(exec(req("/api/v1/preview?url=" + enc(url)).get().build()))
        LinkPreview(url, o.optString("title"), o.optString("image"), o.optString("site"), o.optString("kind") == "video")
    }.getOrNull()

    suspend fun delete(id: String) {
        exec(req("/api/v1/items/$id").delete().build())
    }

    suspend fun clear() {
        exec(req("/api/v1/items").delete().build())
    }

    suspend fun removeDevice(id: String) {
        exec(req("/api/v1/devices/" + URLEncoder.encode(id, "UTF-8")).delete().build())
    }

    fun absolute(url: String) = prefs.server + url

    fun wsRequest(): Request {
        val q = "device=" + enc(prefs.deviceId) + "&name=" + enc(prefs.deviceName) + "&platform=android"
        return Request.Builder()
            .url(prefs.server + "/api/v1/ws?" + q) // OkHttp upgrades http(s) URLs to websockets
            .header("Authorization", "Bearer ${prefs.key}")
            .build()
    }

    private fun enc(s: String) = URLEncoder.encode(s, "UTF-8")
}

private val JSON = "application/json; charset=utf-8".toMediaTypeOrNull()
