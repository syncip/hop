package io.github.syncip.hop

import android.app.Activity
import android.app.Application
import android.app.DownloadManager
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.service.quicksettings.TileService
import android.widget.Toast
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import java.time.Instant

const val CH_SYNC = "sync"
const val CH_INCOMING = "incoming"

class HopApp : Application() {
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)

    override fun onCreate() {
        super.onCreate()
        val nm = getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(NotificationChannel(CH_SYNC, "Hintergrund-Verbindung", NotificationManager.IMPORTANCE_MIN).apply {
            description = "Hält die Verbindung zu hop offen"
            setShowBadge(false)
        })
        nm.createNotificationChannel(NotificationChannel(CH_INCOMING, "Empfangene Inhalte", NotificationManager.IMPORTANCE_DEFAULT).apply {
            description = "Dateien und Texte von deinen anderen Geräten"
        })
        if (Prefs(this).let { it.backgroundSync && it.configured }) SyncService.start(this)
    }
}

fun Context.toast(msg: String) = Toast.makeText(this, msg, Toast.LENGTH_SHORT).show()

fun Context.download(api: Api, item: Item) {
    val dm = getSystemService(DownloadManager::class.java)
    val req = DownloadManager.Request(Uri.parse(api.absolute(item.downloadUrl)))
        .setTitle(item.fileName)
        .setDescription("Aus hop")
        .setMimeType(item.mime)
        .setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED)
        .setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, "hop/" + item.fileName)
    dm.enqueue(req)
    toast("Download gestartet: ${item.fileName}")
}

/** Foreground service: keeps a live connection, copies incoming text, notifies about files. */
class SyncService : Service() {
    private var live: Live? = null
    private lateinit var api: Api
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)

    /** Creation time of the newest item seen so far; null until the list was loaded once. */
    private var newestSeen: Instant? = null

    companion object {
        private const val NOTIF_ID = 1

        fun start(context: Context) {
            ContextCompat.startForegroundService(context, Intent(context, SyncService::class.java))
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, SyncService::class.java))
        }
    }

    override fun onBind(intent: Intent?) = null

    override fun onCreate() {
        super.onCreate()
        api = Api(this)
        ServiceCompat.startForeground(
            this, NOTIF_ID, notification("Verbinde …"),
            if (Build.VERSION.SDK_INT >= 34) ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE else 0,
        )
        live = Live(api) { ev ->
            when (ev) {
                is LiveEvent.State -> {
                    update(if (ev.online) "Verbunden" else "Offline – verbinde erneut …")
                    if (ev.online) catchUp()
                }
                is LiveEvent.Added -> {
                    newestSeen = maxOf(newestSeen ?: ev.item.created, ev.item.created)
                    onItem(ev.item)
                }
                else -> {}
            }
        }.also { it.start() }
        scheduleUpdateCheck(60_000L)
    }

    private val handler = android.os.Handler(android.os.Looper.getMainLooper())

    private fun scheduleUpdateCheck(delay: Long) {
        handler.postDelayed({
            (application as HopApp).scope.launch {
                val u = runCatching { Updater.check(this@SyncService) }.getOrNull()
                if (u != null && Prefs(this@SyncService).notifiedUpdate != u.tag) {
                    Prefs(this@SyncService).notifiedUpdate = u.tag
                    notifyUpdate(u)
                }
            }
            scheduleUpdateCheck(12 * 60 * 60 * 1000L)
        }, delay)
    }

    private fun notifyUpdate(u: AppUpdate) {
        val open = PendingIntent.getActivity(this, 3, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        val n = NotificationCompat.Builder(this, CH_INCOMING)
            .setSmallIcon(R.drawable.ic_stat_hop)
            .setContentTitle("hop ${u.tag} ist verfügbar")
            .setContentText("Tippen, um zu aktualisieren")
            .setContentIntent(open)
            .setAutoCancel(true)
            .build()
        runCatching { getSystemService(NotificationManager::class.java).notify(42, n) }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (!api.prefs.configured || !api.prefs.backgroundSync) stopSelf()
        return START_STICKY
    }

    override fun onDestroy() {
        handler.removeCallbacksAndMessages(null)
        scope.cancel()
        live?.stop()
        super.onDestroy()
    }

    /** Takes over the newest text if it arrived while the connection was down. */
    private fun catchUp() = scope.launch {
        val items = runCatching { api.items() }.getOrNull() ?: return@launch
        val seen = newestSeen
        newestSeen = listOfNotNull(seen, items.maxOfOrNull { it.created }, Instant.EPOCH).max()
        val text = items.filter { it.isText }.maxByOrNull { it.created } ?: return@launch
        if (seen != null && text.created > seen) onItem(text)
    }

    private fun onItem(item: Item) {
        if (item.deviceId == api.prefs.deviceId) return
        val nm = getSystemService(NotificationManager::class.java)
        if (item.isText) {
            if (api.prefs.autoCopy) {
                Clip.write(this, item.text)
            }
            return
        }
        val open = PendingIntent.getActivity(this, 2, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        val n = NotificationCompat.Builder(this, CH_INCOMING)
            .setSmallIcon(R.drawable.ic_stat_hop)
            .setContentTitle("Datei in hop: ${item.fileName}")
            .setContentText("von ${item.deviceName} · ${humanSize(item.size)}")
            .setContentIntent(open)
            .setAutoCancel(true)
            .build()
        runCatching { nm.notify(item.id.hashCode(), n) }
    }

    private fun update(text: String) {
        runCatching { getSystemService(NotificationManager::class.java).notify(NOTIF_ID, notification(text)) }
    }

    private fun notification(text: String): Notification {
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        val send = PendingIntent.getActivity(
            this, 1, Intent(this, ClipSendActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            PendingIntent.FLAG_IMMUTABLE,
        )
        return NotificationCompat.Builder(this, CH_SYNC)
            .setSmallIcon(R.drawable.ic_stat_hop)
            .setContentTitle("hop")
            .setContentText(text)
            .setOngoing(true)
            .setSilent(true)
            .setContentIntent(open)
            .addAction(0, "Zwischenablage senden", send)
            .build()
    }
}

/** Invisible activity: Android only lets focused apps read the clipboard. */
class ClipSendActivity : Activity() {
    private var done = false

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (!hasFocus || done) return
        done = true
        val text = Clip.read(this)
        if (text.isNullOrBlank()) {
            toast("Die Zwischenablage enthält keinen Text")
            finish()
            return
        }
        val app = application as HopApp
        val ctx = applicationContext
        app.scope.launch {
            try {
                Api(ctx).sendText(text)
                ctx.toast("Zwischenablage gesendet")
            } catch (e: Exception) {
                ctx.toast("Senden fehlgeschlagen: ${e.message}")
            }
        }
        finish()
    }
}

class ClipTileService : TileService() {
    override fun onClick() {
        super.onClick()
        val intent = Intent(this, ClipSendActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        if (Build.VERSION.SDK_INT >= 34) {
            startActivityAndCollapse(PendingIntent.getActivity(this, 0, intent, PendingIntent.FLAG_IMMUTABLE))
        } else {
            @Suppress("DEPRECATION", "StartActivityAndCollapseDeprecated")
            startActivityAndCollapse(intent)
        }
    }
}

class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val p = Prefs(context)
        if (p.backgroundSync && p.configured) runCatching { SyncService.start(context) }
    }
}

fun humanSize(n: Long): String = when {
    n >= 1L shl 30 -> "%.1f GB".format(n / (1L shl 30).toDouble())
    n >= 1L shl 20 -> "%.1f MB".format(n / (1L shl 20).toDouble())
    n >= 1L shl 10 -> "%.0f KB".format(n / (1L shl 10).toDouble())
    else -> "$n B"
}
