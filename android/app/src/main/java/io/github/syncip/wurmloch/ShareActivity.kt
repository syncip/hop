package io.github.syncip.wurmloch

import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch

/** Receives text and files from the Android share sheet and the text selection menu. */
class ShareActivity : ComponentActivity() {
    private var status by mutableStateOf("Wird gesendet …")
    private var progress by mutableFloatStateOf(-1f)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val api = Api(this)
        if (!api.prefs.configured) {
            toast("Wurmloch ist noch nicht eingerichtet")
            startActivity(Intent(this, MainActivity::class.java))
            finish()
            return
        }
        setContent {
            WurmlochTheme {
                AlertDialog(
                    onDismissRequest = {},
                    title = { Text("Ins Wurmloch") },
                    text = {
                        Column {
                            Text(status)
                            if (progress >= 0f) {
                                LinearProgressIndicator(progress = { progress }, modifier = Modifier.fillMaxWidth().padding(top = 12.dp))
                            } else {
                                LinearProgressIndicator(modifier = Modifier.fillMaxWidth().padding(top = 12.dp))
                            }
                        }
                    },
                    confirmButton = { TextButton(onClick = { moveTaskToBack(true) }) { Text("Im Hintergrund") } },
                )
            }
        }
        val ctx = applicationContext
        val app = application as WurmlochApp
        // Run in the application scope so uploads continue when the dialog is closed.
        app.scope.launch {
            try {
                val n = send(api)
                ctx.toast(if (n == 1) "Gesendet" else "$n Inhalte gesendet")
            } catch (e: Exception) {
                ctx.toast("Senden fehlgeschlagen: ${e.message}")
            }
            if (!isFinishing) finish()
        }
    }

    private suspend fun send(api: Api): Int {
        val i = intent
        if (i.action == Intent.ACTION_PROCESS_TEXT) {
            val t = i.getCharSequenceExtra(Intent.EXTRA_PROCESS_TEXT)?.toString().orEmpty()
            require(t.isNotBlank()) { "Kein Text markiert" }
            api.sendText(t)
            return 1
        }
        val uris = mutableListOf<Uri>()
        if (i.action == Intent.ACTION_SEND_MULTIPLE) {
            uris += streams(i)
        } else {
            stream(i)?.let { uris += it }
        }
        if (uris.isEmpty()) {
            val t = i.getStringExtra(Intent.EXTRA_TEXT) ?: i.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()
            require(!t.isNullOrBlank()) { "Nichts zum Senden gefunden" }
            api.sendText(t)
            return 1
        }
        uris.forEachIndexed { idx, uri ->
            status = if (uris.size > 1) "Datei ${idx + 1} von ${uris.size} …" else "Datei wird hochgeladen …"
            api.sendUri(uri) { sent, total -> if (total > 0) runOnUiThread { progress = sent.toFloat() / total } }
        }
        return uris.size
    }

    @Suppress("DEPRECATION")
    private fun stream(i: Intent): Uri? =
        if (Build.VERSION.SDK_INT >= 33) i.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java) else i.getParcelableExtra(Intent.EXTRA_STREAM)

    @Suppress("DEPRECATION")
    private fun streams(i: Intent): List<Uri> =
        (if (Build.VERSION.SDK_INT >= 33) i.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java) else i.getParcelableArrayListExtra(Intent.EXTRA_STREAM))
            ?: emptyList()
}
