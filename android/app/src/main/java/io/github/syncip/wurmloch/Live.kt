package io.github.syncip.wurmloch

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.os.Handler
import android.os.Looper
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject

sealed class LiveEvent {
    data class Added(val item: Item) : LiveEvent()
    data class Updated(val item: Item) : LiveEvent()
    data class Deleted(val ids: List<String>) : LiveEvent()
    data class Devices(val devices: List<Device>) : LiveEvent()
    data class State(val online: Boolean, val error: String? = null) : LiveEvent()
}

/** A self-reconnecting websocket to the server. Callbacks arrive on the main thread. */
class Live(private val api: Api, private val onEvent: (LiveEvent) -> Unit) {
    private val main = Handler(Looper.getMainLooper())
    private var ws: WebSocket? = null
    private var running = false
    private var backoff = 1000L

    fun start() {
        if (running) return
        running = true
        connect()
    }

    fun stop() {
        running = false
        main.removeCallbacksAndMessages(null)
        ws?.close(1000, null)
        ws = null
    }

    private fun connect() {
        if (!running || !api.prefs.configured) return
        ws = api.http.newWebSocket(api.wsRequest(), object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                backoff = 1000L
                main.post { onEvent(LiveEvent.State(true)) }
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                val ev = runCatching { parse(JSONObject(text)) }.getOrNull() ?: return
                main.post { onEvent(ev) }
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) = retry(webSocket, null)

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) =
                retry(webSocket, if (response?.code == 401) "Schlüssel ungültig" else t.message)
        })
    }

    private fun retry(socket: WebSocket, error: String?) {
        main.post {
            if (socket != ws) return@post
            onEvent(LiveEvent.State(false, error))
            if (!running) return@post
            main.postDelayed({ connect() }, backoff)
            backoff = (backoff * 2).coerceAtMost(30_000L)
        }
    }

    private fun parse(o: JSONObject): LiveEvent? = when (o.optString("type")) {
        "item.added" -> LiveEvent.Added(Item.from(o.getJSONObject("item")))
        "item.updated" -> LiveEvent.Updated(Item.from(o.getJSONObject("item")))
        "items.deleted" -> {
            val a = o.getJSONArray("ids")
            LiveEvent.Deleted((0 until a.length()).map { a.getString(it) })
        }
        "devices" -> LiveEvent.Devices(Device.list(o.optJSONArray("devices")))
        else -> null
    }
}

object Clip {
    /** Text we put into the clipboard ourselves – never sent back. */
    @Volatile var lastWritten: String? = null

    fun write(context: Context, text: String, label: String = "Wurmloch") {
        lastWritten = text
        val cm = context.getSystemService(ClipboardManager::class.java)
        cm.setPrimaryClip(ClipData.newPlainText(label, text))
    }

    /** Only works while one of our activities has focus (Android 10+). */
    fun read(context: Context): String? {
        val cm = context.getSystemService(ClipboardManager::class.java)
        val clip = cm.primaryClip ?: return null
        if (clip.itemCount == 0) return null
        return clip.getItemAt(0).coerceToText(context)?.toString()
    }
}
