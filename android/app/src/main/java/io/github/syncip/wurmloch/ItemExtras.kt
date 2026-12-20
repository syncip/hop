package io.github.syncip.wurmloch

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import android.util.LruCache
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withLink
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.Request

// ---------- links in texts ----------

private val linkRe = Regex("""\b(?:https?://|www\.)[^\s<>"'`]+""", RegexOption.IGNORE_CASE)

data class FoundLink(val start: Int, val end: Int, val url: String)

private fun trimLink(raw: String): String {
    var u = raw
    while (u.isNotEmpty() && u.last() in ".,;:!?'\"»”)]}>") {
        val last = u.last()
        val open = mapOf(')' to '(', ']' to '[', '}' to '{')[last]
        if (open != null && u.count { it == open } >= u.count { it == last }) break
        u = u.dropLast(1)
    }
    return u
}

fun findLinks(text: String): List<FoundLink> = linkRe.findAll(text).mapNotNull { m ->
    val raw = trimLink(m.value)
    if (raw.isEmpty()) return@mapNotNull null
    val url = if (raw.startsWith("www.", ignoreCase = true)) "https://$raw" else raw
    FoundLink(m.range.first, m.range.first + raw.length, url)
}.toList()

/** Text with tappable links (opened in the browser / the matching app). */
fun linkified(text: String, color: Color): AnnotatedString = buildAnnotatedString {
    var pos = 0
    val style = TextLinkStyles(SpanStyle(color = color, textDecoration = TextDecoration.Underline))
    for (l in findLinks(text)) {
        append(text.substring(pos, l.start))
        withLink(LinkAnnotation.Url(l.url, style)) { append(text.substring(l.start, l.end)) }
        pos = l.end
    }
    append(text.substring(pos))
}

// ---------- link previews ----------

data class LinkPreview(val url: String, val title: String, val image: String, val site: String, val video: Boolean)

object LinkPreviews {
    private val data = HashMap<String, LinkPreview?>()
    private val images = object : LruCache<String, Bitmap>(8 * 1024 * 1024) {
        override fun sizeOf(key: String, value: Bitmap) = value.byteCount
    }

    suspend fun get(api: Api, url: String): LinkPreview? {
        synchronized(data) { if (data.containsKey(url)) return data[url] }
        val p = api.preview(url)
        synchronized(data) { data[url] = p }
        return p
    }

    suspend fun image(url: String): Bitmap? {
        images.get(url)?.let { return it }
        return withContext(Dispatchers.IO) {
            runCatching {
                Api.shared.newCall(Request.Builder().url(url).header("User-Agent", "hop-android").build()).execute().use { r ->
                    val body = r.body ?: return@runCatching null
                    if (!r.isSuccessful || body.contentLength() > 5_000_000) return@runCatching null
                    val bytes = body.bytes()
                    val o = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, o)
                    var sample = 1
                    while (o.outWidth / (sample * 2) >= 320) sample *= 2
                    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, BitmapFactory.Options().apply { inSampleSize = sample })
                }
            }.getOrNull()?.also { images.put(url, it) }
        }
    }
}

@Composable
fun LinkPreviewCard(api: Api, url: String) {
    val p by produceState<LinkPreview?>(null, url) { value = LinkPreviews.get(api, url) }
    val prev = p ?: return
    if (prev.title.isBlank() && prev.image.isBlank()) return
    val bmp by produceState<Bitmap?>(null, prev.image) { if (prev.image.isNotBlank()) value = LinkPreviews.image(prev.image) }
    val uri = LocalUriHandler.current
    Row(
        Modifier.padding(top = 8.dp).fillMaxWidth().clip(RoundedCornerShape(10.dp))
            .background(MaterialTheme.colorScheme.surfaceVariant)
            .clickable { runCatching { uri.openUri(url) } }.padding(6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (prev.image.isNotBlank()) {
            Box(Modifier.size(width = 96.dp, height = 54.dp).clip(RoundedCornerShape(6.dp)).background(Color.Black.copy(alpha = .15f)), contentAlignment = Alignment.Center) {
                bmp?.let { Image(it.asImageBitmap(), null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop) }
                if (prev.video) {
                    Box(Modifier.size(26.dp).clip(CircleShape).background(Color.Black.copy(alpha = .55f)), contentAlignment = Alignment.Center) {
                        Icon(Icons.Default.PlayArrow, null, tint = Color.White, modifier = Modifier.size(18.dp))
                    }
                }
            }
            Spacer(Modifier.width(10.dp))
        }
        Column(Modifier.weight(1f)) {
            Text(prev.title.ifBlank { url }, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyMedium)
            Text(prev.site.ifBlank { Uri.parse(url).host ?: "" }, maxLines = 1, overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

// ---------- audio / video player ----------

/** Plays audio and video straight from the server (streamed with range requests, nothing is saved). */
@androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)
@Composable
fun MediaPlayerDialog(api: Api, item: Item, onClose: () -> Unit) {
    val ctx = androidx.compose.ui.platform.LocalContext.current
    var error by remember { mutableStateOf<String?>(null) }
    val player = remember {
        androidx.media3.exoplayer.ExoPlayer.Builder(ctx).build().apply {
            setMediaItem(androidx.media3.common.MediaItem.fromUri(api.absolute(item.downloadUrl) + "?inline=1"))
            addListener(object : androidx.media3.common.Player.Listener {
                override fun onPlayerError(e: androidx.media3.common.PlaybackException) {
                    error = when (e.errorCode) {
                        androidx.media3.common.PlaybackException.ERROR_CODE_DECODER_INIT_FAILED,
                        androidx.media3.common.PlaybackException.ERROR_CODE_DECODER_QUERY_FAILED,
                        androidx.media3.common.PlaybackException.ERROR_CODE_DECODING_FORMAT_UNSUPPORTED,
                        androidx.media3.common.PlaybackException.ERROR_CODE_DECODING_FORMAT_EXCEEDS_CAPABILITIES ->
                            "Dieses Format (oder diese Auflösung) kann das Gerät nicht abspielen – bitte herunterladen."
                        androidx.media3.common.PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_FAILED,
                        androidx.media3.common.PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_TIMEOUT ->
                            "Server nicht erreichbar."
                        else -> "Wiedergabe nicht möglich (${e.errorCodeName})."
                    }
                }
            })
            prepare()
            playWhenReady = true
        }
    }
    DisposableEffect(Unit) { onDispose { player.release() } }
    Dialog(onDismissRequest = onClose, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Column(Modifier.fillMaxWidth().background(Color.Black).padding(bottom = 8.dp)) {
            Row(Modifier.fillMaxWidth().padding(start = 14.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(item.fileName, color = Color.White, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                IconButton(onClick = onClose) { Icon(Icons.Default.Close, "Schließen", tint = Color.White) }
            }
            Box(contentAlignment = Alignment.Center) {
                AndroidView(
                    factory = { c ->
                        (android.view.LayoutInflater.from(c).inflate(R.layout.player_view, null) as androidx.media3.ui.PlayerView).apply {
                            this.player = player
                            controllerShowTimeoutMs = if (item.isAudio) 0 else 3000
                            controllerHideOnTouch = !item.isAudio
                            controllerAutoShow = true
                            showController()
                        }
                    },
                    modifier = Modifier.fillMaxWidth().height(if (item.isAudio) 140.dp else 260.dp),
                )
                error?.let {
                    Text(it, color = Color.White, modifier = Modifier.background(Color.Black.copy(alpha = .7f)).padding(16.dp))
                }
            }
        }
    }
}

// ---------- video thumbnails ----------

private val videoThumbs = object : LruCache<String, Bitmap>(12 * 1024 * 1024) {
    override fun sizeOf(key: String, value: Bitmap) = value.byteCount
}

/** First frame of a video, read from the server (only the needed byte ranges). */
@Composable
fun VideoThumb(api: Api, item: Item, onPlay: () -> Unit) {
    val bmp by produceState(videoThumbs.get(item.id), item.id) {
        if (value == null) value = withContext(Dispatchers.IO) {
            runCatching {
                val r = android.media.MediaMetadataRetriever()
                try {
                    r.setDataSource(api.absolute(item.downloadUrl) + "?inline=1", HashMap())
                    r.getScaledFrameAtTime(1_000_000, android.media.MediaMetadataRetriever.OPTION_CLOSEST_SYNC, 720, 720)
                } finally {
                    r.release()
                }
            }.getOrNull()?.also { videoThumbs.put(item.id, it) }
        }
    }
    Box(
        Modifier.padding(top = 8.dp).fillMaxWidth().height(180.dp).clip(RoundedCornerShape(10.dp))
            .background(Color.Black).clickable(onClick = onPlay),
        contentAlignment = Alignment.Center,
    ) {
        bmp?.let { Image(it.asImageBitmap(), null, Modifier.fillMaxSize(), contentScale = ContentScale.Fit) }
        Box(Modifier.size(52.dp).clip(CircleShape).background(Color.Black.copy(alpha = .55f)), contentAlignment = Alignment.Center) {
            Icon(Icons.Default.PlayArrow, "Abspielen", tint = Color.White, modifier = Modifier.size(34.dp))
        }
    }
}

// ---------- editing ----------

@Composable
fun EditItemDialog(item: Item, onDismiss: () -> Unit, onSave: (String) -> Unit) {
    var value by remember { mutableStateOf(if (item.isText) item.text else item.fileName) }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(if (item.isText) "Text bearbeiten" else "Umbenennen") },
        text = {
            OutlinedTextField(
                value, { value = it }, modifier = Modifier.fillMaxWidth(),
                minLines = if (item.isText) 4 else 1, maxLines = if (item.isText) 12 else 2, singleLine = !item.isText,
            )
        },
        confirmButton = {
            TextButton(onClick = { onSave(value) }, enabled = value.isNotBlank() && value != (if (item.isText) item.text else item.fileName)) { Text("Speichern") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Abbrechen") } },
    )
}
