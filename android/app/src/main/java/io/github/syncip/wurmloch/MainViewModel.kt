package io.github.syncip.wurmloch

import android.app.Application
import android.net.Uri
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.launch

class MainViewModel(app: Application) : AndroidViewModel(app) {
    val api = Api(app)
    val prefs get() = api.prefs

    var configured by mutableStateOf(prefs.configured)
        private set
    var userName by mutableStateOf("")
        private set
    var online by mutableStateOf(false)
        private set
    var connError by mutableStateOf<String?>(null)
        private set
    var busy by mutableStateOf(false)
        private set
    var uploadProgress by mutableStateOf<Float?>(null)
        private set
    var message by mutableStateOf<String?>(null)

    var update by mutableStateOf<AppUpdate?>(null)
        private set
    var showUpdateDialog by mutableStateOf(false)
    var updateProgress by mutableStateOf<Float?>(null)
        private set

    var maskSecrets by mutableStateOf(Prefs(app).maskSecrets)

    val items = mutableStateListOf<Item>()
    val devices = mutableStateListOf<Device>()

    // setup form (prefilled by QR code / pairing link)
    var formServer by mutableStateOf(prefs.server)
    var formKey by mutableStateOf(prefs.key)
    var formName by mutableStateOf(prefs.deviceName)

    private val live = Live(api) { ev ->
        when (ev) {
            is LiveEvent.State -> {
                online = ev.online
                connError = ev.error
                if (ev.online) refresh()
            }
            is LiveEvent.Added -> {
                if (items.none { it.id == ev.item.id }) items.add(0, ev.item)
                if (ev.item.isText && ev.item.deviceId != prefs.deviceId && prefs.autoCopy && !prefs.backgroundSync) {
                    Clip.write(getApplication(), ev.item.text)
                }
            }
            is LiveEvent.Updated -> items.indexOfFirst { it.id == ev.item.id }.takeIf { it >= 0 }?.let { items[it] = ev.item }
            is LiveEvent.Deleted -> items.removeAll { it.id in ev.ids }
            is LiveEvent.Devices -> devices.replaceAllWith(ev.devices)
        }
    }

    private fun <T> MutableList<T>.replaceAllWith(n: List<T>) {
        clear()
        addAll(n)
    }

    fun onStart() {
        if (configured) live.start()
        checkForUpdate(false)
    }

    fun checkForUpdate(manual: Boolean) = viewModelScope.launch {
        if (Updater.isDevBuild) {
            if (manual) message = "Entwicklerversion – keine Updates"
            return@launch
        }
        try {
            val u = Updater.check(getApplication(), force = manual)
            val isNew = u != null && u.tag != update?.tag
            update = u
            if (u != null && (manual || isNew)) showUpdateDialog = true
            if (u == null && manual) message = "hop ist aktuell (${BuildConfig.VERSION_NAME})"
        } catch (e: Exception) {
            if (manual) message = e.message
        }
    }

    fun installUpdate() = viewModelScope.launch {
        val u = update ?: return@launch
        val ctx = getApplication<Application>()
        if (!Updater.canInstall(ctx)) {
            message = "Bitte „Installation aus dieser Quelle zulassen“ aktivieren und dann erneut tippen."
            Updater.openInstallPermission(ctx)
            return@launch
        }
        try {
            updateProgress = 0f
            val apk = Updater.download(ctx, u) { p -> updateProgress = p }
            showUpdateDialog = false
            Updater.install(ctx, apk)
        } catch (e: Exception) {
            message = "Update fehlgeschlagen: ${e.message}"
        } finally {
            updateProgress = null
        }
    }

    fun onStop() = live.stop()

    fun refresh() = viewModelScope.launch {
        try {
            items.replaceAllWith(api.items())
            devices.replaceAllWith(api.devices())
            if (userName.isEmpty()) userName = api.me().userName
        } catch (e: ApiException) {
            if (e.status == 401) connError = "Schlüssel ungültig"
            else message = e.message
        }
    }

    fun applyPairLink(link: String): Boolean {
        val p = runCatching { Api.parsePairLink(link) }.getOrNull() ?: return false
        formServer = p.first
        formKey = p.second
        return true
    }

    fun connect() = viewModelScope.launch {
        busy = true
        try {
            val server = Api.normalizeServer(formServer)
            val key = formKey.trim().lowercase()
            prefs.deviceName = formName.trim().ifEmpty { prefs.deviceName }
            val me = api.me(server, key)
            prefs.server = server
            prefs.key = key
            userName = me.userName
            configured = true
            live.stop()
            live.start()
            refresh()
            if (prefs.backgroundSync) SyncService.start(getApplication())
        } catch (e: Exception) {
            message = "Verbindung fehlgeschlagen: ${e.message}"
        } finally {
            busy = false
        }
    }

    fun disconnect() = viewModelScope.launch {
        runCatching { api.removeDevice(prefs.deviceId) }
        live.stop()
        SyncService.stop(getApplication())
        prefs.clear()
        items.clear()
        devices.clear()
        formKey = ""
        configured = false
        online = false
    }

    fun rename(name: String) = viewModelScope.launch {
        if (name.isBlank()) return@launch
        prefs.deviceName = name.trim()
        runCatching { devices.replaceAllWith(api.renameSelf()) }
        // reconnect so the live connection carries the new name
        live.stop()
        live.start()
    }

    fun setBackgroundSync(on: Boolean) {
        prefs.backgroundSync = on
        if (on) SyncService.start(getApplication()) else SyncService.stop(getApplication())
    }

    fun sendText(text: String) = viewModelScope.launch {
        if (text.isBlank()) return@launch
        try {
            val it = api.sendText(text)
            if (items.none { x -> x.id == it.id }) items.add(0, it)
            message = "Gesendet"
        } catch (e: Exception) {
            message = e.message
        }
    }

    fun sendClipboard() {
        val t = Clip.read(getApplication())
        if (t.isNullOrBlank()) {
            message = "Die Zwischenablage enthält keinen Text"
            return
        }
        sendText(t)
    }

    fun sendFiles(uris: List<Uri>) = viewModelScope.launch {
        for (u in uris) {
            try {
                uploadProgress = 0f
                val it = api.sendUri(u) { s, t -> if (t > 0) uploadProgress = s.toFloat() / t }
                if (items.none { x -> x.id == it.id }) items.add(0, it)
                message = "„${it.fileName}“ hochgeladen"
            } catch (e: Exception) {
                message = "Upload fehlgeschlagen: ${e.message}"
            } finally {
                uploadProgress = null
            }
        }
    }

    fun copy(item: Item) {
        Clip.write(getApplication(), item.text)
        message = "Kopiert"
    }

    private fun replaceItem(it: Item) {
        items.indexOfFirst { x -> x.id == it.id }.takeIf { i -> i >= 0 }?.let { i -> items[i] = it }
    }

    fun editText(item: Item, text: String) = viewModelScope.launch {
        try {
            replaceItem(api.updateItem(item.id, org.json.JSONObject().put("text", text)))
            message = "Gespeichert"
        } catch (e: Exception) {
            message = e.message
        }
    }

    fun renameFile(item: Item, name: String) = viewModelScope.launch {
        try {
            replaceItem(api.updateItem(item.id, org.json.JSONObject().put("file_name", name)))
            message = "Umbenannt"
        } catch (e: Exception) {
            message = e.message
        }
    }

    /** Creates the public link if needed and copies it. */
    fun copyPublicLink(item: Item) = viewModelScope.launch {
        try {
            val it = if (item.shareUrl.isBlank()) api.share(item.id).also { s -> replaceItem(s) } else item
            Clip.write(getApplication(), api.absolute(it.shareUrl), "hop-Link")
            message = "Öffentlicher Link kopiert"
        } catch (e: Exception) {
            message = e.message
        }
    }

    fun unshare(item: Item) = viewModelScope.launch {
        try {
            replaceItem(api.unshare(item.id))
            message = "Link deaktiviert"
        } catch (e: Exception) {
            message = e.message
        }
    }

    fun delete(item: Item) = viewModelScope.launch {
        try {
            api.delete(item.id)
            items.removeAll { it.id == item.id }
        } catch (e: Exception) {
            message = e.message
        }
    }

    fun clearAll() = viewModelScope.launch {
        try {
            api.clear()
            items.clear()
        } catch (e: Exception) {
            message = e.message
        }
    }

    fun removeDevice(d: Device) = viewModelScope.launch {
        runCatching { api.removeDevice(d.id) }
        refresh()
    }

    override fun onCleared() {
        live.stop()
    }
}
