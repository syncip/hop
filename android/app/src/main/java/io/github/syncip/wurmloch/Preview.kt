package io.github.syncip.wurmloch

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.LruCache
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Download
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.Request

/** Loads image previews straight from the server (signed link), without saving a file. */
object Previews {
    private const val MAX_BYTES = 30L * 1024 * 1024
    private val cache = object : LruCache<String, Bitmap>(24 * 1024 * 1024) {
        override fun sizeOf(key: String, value: Bitmap) = value.byteCount
    }

    fun canPreview(item: Item) =
        !item.isText && item.size in 1..MAX_BYTES &&
            item.mime in setOf("image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/heic", "image/heif")

    suspend fun load(api: Api, item: Item, maxPx: Int): Bitmap? {
        val key = "${item.id}@$maxPx"
        cache.get(key)?.let { return it }
        return withContext(Dispatchers.IO) {
            runCatching {
                val req = Request.Builder().url(api.absolute(item.downloadUrl) + "?inline=1").build()
                val bytes = Api.shared.newCall(req).execute().use { r ->
                    if (!r.isSuccessful) return@runCatching null
                    r.body?.bytes() ?: return@runCatching null
                }
                val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
                var sample = 1
                while (bounds.outWidth / (sample * 2) >= maxPx || bounds.outHeight / (sample * 2) >= maxPx) sample *= 2
                BitmapFactory.decodeByteArray(bytes, 0, bytes.size, BitmapFactory.Options().apply { inSampleSize = sample })
            }.getOrNull()?.also { cache.put(key, it) }
        }
    }
}

@Composable
fun rememberPreview(api: Api, item: Item, maxPx: Int): Bitmap? {
    val bmp by produceState<Bitmap?>(null, item.id, maxPx) { value = Previews.load(api, item, maxPx) }
    return bmp
}

/** Small preview inside the item card; tap opens the full view. */
@Composable
fun ImagePreview(api: Api, item: Item, onOpen: () -> Unit) {
    val bmp = rememberPreview(api, item, 720)
    Box(
        Modifier.padding(top = 8.dp).fillMaxWidth().heightIn(min = 80.dp, max = 220.dp)
            .clip(RoundedCornerShape(10.dp)).background(MaterialTheme.colorScheme.surfaceVariant)
            .clickable(onClick = onOpen),
        contentAlignment = Alignment.Center,
    ) {
        if (bmp == null) {
            CircularProgressIndicator(Modifier.size(24.dp), strokeWidth = 2.dp)
        } else {
            Image(bmp.asImageBitmap(), item.fileName, Modifier.fillMaxWidth(), contentScale = ContentScale.Fit)
        }
    }
}

/** Full-screen image viewer with pinch-to-zoom and a download button. */
@Composable
fun ImageViewer(api: Api, item: Item, onDownload: () -> Unit, onClose: () -> Unit) {
    Dialog(onDismissRequest = onClose, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        val bmp = rememberPreview(api, item, 2048)
        var scale by remember { mutableFloatStateOf(1f) }
        var offsetX by remember { mutableFloatStateOf(0f) }
        var offsetY by remember { mutableFloatStateOf(0f) }
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            if (bmp == null) {
                CircularProgressIndicator(Modifier.align(Alignment.Center), color = Color.White)
            } else {
                Image(
                    bmp.asImageBitmap(), item.fileName,
                    Modifier.fillMaxSize()
                        .pointerInput(Unit) {
                            detectTransformGestures { _, pan, zoom, _ ->
                                scale = (scale * zoom).coerceIn(1f, 6f)
                                if (scale == 1f) { offsetX = 0f; offsetY = 0f } else { offsetX += pan.x; offsetY += pan.y }
                            }
                        }
                        .graphicsLayer(scaleX = scale, scaleY = scale, translationX = offsetX, translationY = offsetY),
                    contentScale = ContentScale.Fit,
                )
            }
            Row(
                Modifier.align(Alignment.TopCenter).fillMaxWidth().background(Color.Black.copy(alpha = 0.5f))
                    .statusBarsPadding().padding(horizontal = 8.dp, vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                IconButton(onClick = onClose) { Icon(Icons.Default.Close, "Schließen", tint = Color.White) }
                Text(
                    item.fileName, color = Color.White, maxLines = 1, modifier = Modifier.weight(1f),
                    style = MaterialTheme.typography.titleSmall,
                )
                IconButton(onClick = onDownload) { Icon(Icons.Default.Download, "Herunterladen", tint = Color.White) }
            }
        }
    }
}

/** Same heuristic as the desktop client and web UI: could this text be a password or token? */
fun looksLikeSecret(raw: String): Boolean {
    val s = raw.trim()
    val n = s.codePointCount(0, s.length)
    if (n < 8 || n > 128 || s.any { it.isWhitespace() }) return false
    if (n >= 16 && Regex("^(ghp_|gho_|github_pat_|glpat-|sk-|sk_live_|pk_live_|xox[abpr]-|AKIA|eyJ)").containsMatchIn(s)) return true
    val low = s.lowercase()
    if ("://" in low || low.startsWith("www.") || Regex("^[^@\\s]+@[^@\\s]+\\.[A-Za-z]{2,}$").matches(s) ||
        s.startsWith("/") || s.startsWith("~/") || '\\' in s || Regex("^[0-9 .,:/+\\-()]+$").matches(s)
    ) return false
    var lower = false; var upper = false; var digit = false; var symbol = false
    for (c in s) when {
        c.isLowerCase() -> lower = true
        c.isUpperCase() -> upper = true
        c.isDigit() -> digit = true
        c in ",.;:'\"-()" -> {}
        else -> symbol = true
    }
    if (listOf(lower, upper, digit, symbol).count { it } >= 3) return true
    return n >= 20 && digit && (lower || upper)
}
