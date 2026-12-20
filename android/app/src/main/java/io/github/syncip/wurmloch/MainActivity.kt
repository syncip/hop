package io.github.syncip.wurmloch

import android.Manifest
import android.content.Intent
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.Send
import androidx.compose.material.icons.filled.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import com.journeyapps.barcodescanner.ScanContract
import com.journeyapps.barcodescanner.ScanOptions
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

class MainActivity : ComponentActivity() {
    private val vm: MainViewModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        handleIntent(intent)
        lifecycle.addObserver(object : DefaultLifecycleObserver {
            override fun onStart(owner: LifecycleOwner) = vm.onStart()
            override fun onStop(owner: LifecycleOwner) = vm.onStop()
        })
        setContent { WurmlochTheme { Root(vm) } }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handleIntent(intent)
    }

    private fun handleIntent(i: Intent?) {
        val data = i?.data ?: return
        if ((data.scheme == "hop" || data.scheme == "wurmloch") && vm.applyPairLink(data.toString())) {
            vm.message = "Kopplungs-Link übernommen – bitte auf „Verbinden“ tippen"
            if (vm.configured) vm.disconnectForRepair()
        }
    }
}

private fun MainViewModel.disconnectForRepair() {
    // Keep the form values from the link, show the setup screen again.
    val s = formServer
    val k = formKey
    disconnect().invokeOnCompletion {
        formServer = s
        formKey = k
    }
}

// ---------------- theme ----------------

private val Purple = Color(0xFF6A4CFF)

@Composable
fun WurmlochTheme(content: @Composable () -> Unit) {
    val dark = isSystemInDarkTheme()
    val scheme = if (dark) darkColorScheme(
        primary = Color(0xFF8B73FF), onPrimary = Color.White,
        primaryContainer = Color(0xFF2A2447), onPrimaryContainer = Color(0xFFE5DEFF),
        background = Color(0xFF12111A), surface = Color(0xFF12111A),
        surfaceContainer = Color(0xFF1C1A27), surfaceContainerHigh = Color(0xFF242133),
        surfaceContainerLow = Color(0xFF181622),
    ) else lightColorScheme(
        primary = Purple, onPrimary = Color.White,
        primaryContainer = Color(0xFFEEEAFF), onPrimaryContainer = Color(0xFF2A1A80),
        background = Color(0xFFF6F5FB), surface = Color(0xFFF6F5FB),
        surfaceContainer = Color.White, surfaceContainerLow = Color.White,
    )
    MaterialTheme(colorScheme = scheme, content = content)
}

// ---------------- root ----------------

@Composable
fun Root(vm: MainViewModel) {
    val snack = remember { SnackbarHostState() }
    LaunchedEffect(vm.message) {
        vm.message?.let {
            snack.showSnackbar(it)
            vm.message = null
        }
    }
    Scaffold(snackbarHost = { SnackbarHost(snack) }, contentWindowInsets = WindowInsets(0, 0, 0, 0)) { pad ->
        Box(Modifier.padding(pad).fillMaxSize()) {
            if (vm.configured) MainScreen(vm) else SetupScreen(vm)
        }
    }
    if (vm.showUpdateDialog) vm.update?.let { UpdateDialog(vm, it) }
}

@Composable
fun UpdateDialog(vm: MainViewModel, u: AppUpdate) {
    val progress = vm.updateProgress
    AlertDialog(
        onDismissRequest = { if (progress == null) vm.showUpdateDialog = false },
        icon = { Icon(Icons.Default.SystemUpdate, null) },
        title = { Text("Update auf ${u.tag}") },
        text = {
            Column {
                Text("Installiert ist ${BuildConfig.VERSION_NAME}. Die neue Version wird heruntergeladen und installiert – deine Einstellungen bleiben erhalten.")
                if (progress != null) {
                    LinearProgressIndicator(progress = { progress }, modifier = Modifier.fillMaxWidth().padding(top = 16.dp))
                }
            }
        },
        confirmButton = {
            TextButton(onClick = { vm.installUpdate() }, enabled = progress == null) { Text("Jetzt aktualisieren") }
        },
        dismissButton = {
            TextButton(onClick = { vm.showUpdateDialog = false }, enabled = progress == null) { Text("Später") }
        },
    )
}

// ---------------- setup ----------------

@Composable
fun SetupScreen(vm: MainViewModel) {
    val scan = rememberLauncherForActivityResult(ScanContract()) { r ->
        val txt = r.contents ?: return@rememberLauncherForActivityResult
        if (vm.applyPairLink(txt)) vm.connect() else vm.message = "Kein hop-QR-Code"
    }
    var showKey by remember { mutableStateOf(false) }
    Column(
        Modifier.fillMaxSize().systemBarsPadding().imePadding().verticalScroll(rememberScrollState()).padding(24.dp),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Logo(72)
        Spacer(Modifier.height(12.dp))
        Text("hop", style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.Bold)
        Text("Eine Zwischenablage für alle deine Geräte", color = MaterialTheme.colorScheme.onSurfaceVariant)
        Spacer(Modifier.height(28.dp))
        Button(
            onClick = {
                scan.launch(ScanOptions().setPrompt("QR-Code aus der hop-Weboberfläche scannen").setBeepEnabled(false).setOrientationLocked(false))
            },
            modifier = Modifier.fillMaxWidth().height(52.dp),
        ) {
            Icon(Icons.Default.QrCodeScanner, null)
            Spacer(Modifier.width(8.dp))
            Text("QR-Code scannen")
        }
        Spacer(Modifier.height(20.dp))
        Text("oder manuell eingeben", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Spacer(Modifier.height(8.dp))
        OutlinedTextField(
            vm.formServer, { vm.formServer = it }, label = { Text("Server") },
            placeholder = { Text("https://clip.example.com") }, singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri), modifier = Modifier.fillMaxWidth(),
        )
        OutlinedTextField(
            vm.formKey, { vm.formKey = it }, label = { Text("Schlüssel") }, singleLine = true,
            visualTransformation = if (showKey) androidx.compose.ui.text.input.VisualTransformation.None else PasswordVisualTransformation(),
            trailingIcon = {
                IconButton(onClick = { showKey = !showKey }) { Icon(if (showKey) Icons.Default.VisibilityOff else Icons.Default.Visibility, null) }
            },
            modifier = Modifier.fillMaxWidth(),
        )
        OutlinedTextField(vm.formName, { vm.formName = it }, label = { Text("Name dieses Geräts") }, singleLine = true, modifier = Modifier.fillMaxWidth())
        Spacer(Modifier.height(16.dp))
        FilledTonalButton(onClick = { vm.connect() }, enabled = !vm.busy, modifier = Modifier.fillMaxWidth().height(48.dp)) {
            if (vm.busy) CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp) else Text("Verbinden")
        }
    }
}

@Composable
fun Logo(size: Int) {
    Box(
        Modifier.size(size.dp).clip(RoundedCornerShape((size / 4).dp)).background(MaterialTheme.colorScheme.primary),
        contentAlignment = Alignment.Center,
    ) {
        Icon(painterResourceStat(), null, tint = Color.White, modifier = Modifier.size((size * 0.6).dp))
    }
}

@Composable
private fun painterResourceStat() = androidx.compose.ui.res.painterResource(R.drawable.ic_stat_wurmloch)

// ---------------- main ----------------

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MainScreen(vm: MainViewModel) {
    var tab by rememberSaveable { mutableIntStateOf(0) }
    var showText by remember { mutableStateOf(false) }
    var showSettings by remember { mutableStateOf(false) }
    val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        if (uris.isNotEmpty()) vm.sendFiles(uris)
    }

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Logo(30)
                    Spacer(Modifier.width(10.dp))
                    Column {
                        Text("hop", fontWeight = FontWeight.Bold)
                        Text(
                            if (vm.online) "verbunden · ${vm.userName}" else (vm.connError ?: "offline"),
                            style = MaterialTheme.typography.labelSmall,
                            color = if (vm.online) Color(0xFF1F9D55) else MaterialTheme.colorScheme.error,
                        )
                    }
                }
            },
            actions = {
                if (vm.update != null) {
                    IconButton(onClick = { vm.showUpdateDialog = true }) {
                        Icon(Icons.Default.SystemUpdate, "Update verfügbar", tint = MaterialTheme.colorScheme.primary)
                    }
                }
                IconButton(onClick = { vm.refresh() }) { Icon(Icons.Default.Refresh, "Aktualisieren") }
                IconButton(onClick = { showSettings = true }) { Icon(Icons.Default.Settings, "Einstellungen") }
            },
        )
        PrimaryTabRow(selectedTabIndex = tab) {
            Tab(tab == 0, { tab = 0 }, text = { Text("Inhalte (${vm.items.size})") })
            Tab(tab == 1, { tab = 1 }, text = { Text("Geräte (${vm.devices.count { it.online }}/${vm.devices.size})") })
        }
        vm.uploadProgress?.let { LinearProgressIndicator(progress = { it }, modifier = Modifier.fillMaxWidth()) }
        Box(Modifier.weight(1f)) {
            if (tab == 0) ItemList(vm) else DeviceList(vm)
        }
        Surface(tonalElevation = 3.dp, color = MaterialTheme.colorScheme.surfaceContainer) {
            Row(
                Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = 12.dp, vertical = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                val pad = PaddingValues(horizontal = 10.dp, vertical = 10.dp)
                Button(onClick = { vm.sendClipboard() }, modifier = Modifier.weight(1.7f), contentPadding = pad) {
                    Icon(Icons.Default.ContentPaste, null, Modifier.size(18.dp))
                    Spacer(Modifier.width(6.dp))
                    Text("Zwischenablage", maxLines = 1, softWrap = false)
                }
                FilledTonalButton(onClick = { pick.launch(arrayOf("*/*")) }, modifier = Modifier.weight(1f), contentPadding = pad) {
                    Icon(Icons.Default.AttachFile, null, Modifier.size(18.dp))
                    Text("Datei", maxLines = 1, softWrap = false)
                }
                FilledTonalButton(onClick = { showText = true }, modifier = Modifier.weight(1f), contentPadding = pad) {
                    Icon(Icons.Default.Edit, null, Modifier.size(18.dp))
                    Text("Text", maxLines = 1, softWrap = false)
                }
            }
        }
    }
    if (showText) TextDialog(onDismiss = { showText = false }) { vm.sendText(it); showText = false }
    if (showSettings) SettingsDialog(vm) { showSettings = false }
}

@Composable
fun ItemList(vm: MainViewModel) {
    val ctx = LocalContext.current
    var confirmClear by remember { mutableStateOf(false) }
    if (vm.items.isEmpty()) {
        Empty("Noch nichts in hop.\nTeile etwas aus einer App oder kopiere es auf einem anderen Gerät.")
        return
    }
    val listState = rememberLazyListState()
    val newest = vm.items.firstOrNull()?.id
    LaunchedEffect(newest) { if (listState.firstVisibleItemIndex <= 3) listState.animateScrollToItem(0) }
    LazyColumn(state = listState, contentPadding = PaddingValues(12.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        items(vm.items, key = { it.id }) { item ->
            ItemCard(
                item, self = item.deviceId == vm.prefs.deviceId, api = vm.api, mask = vm.maskSecrets,
                onCopy = { vm.copy(item) },
                onDownload = { ctx.download(vm.api, item) },
                onShareApp = {
                    val send = Intent(Intent.ACTION_SEND).apply {
                        if (item.isText) {
                            type = "text/plain"; putExtra(Intent.EXTRA_TEXT, item.text)
                        } else {
                            type = "text/plain"; putExtra(Intent.EXTRA_TEXT, vm.api.absolute(item.downloadUrl))
                        }
                    }
                    ctx.startActivity(Intent.createChooser(send, "Teilen"))
                },
                onPublicLink = { vm.copyPublicLink(item) },
                onUnshare = { vm.unshare(item) },
                onEdit = { v -> if (item.isText) vm.editText(item, v) else vm.renameFile(item, v) },
                onDelete = { vm.delete(item) },
            )
        }
        item {
            TextButton(onClick = { confirmClear = true }, modifier = Modifier.fillMaxWidth()) {
                Text("Alles löschen", color = MaterialTheme.colorScheme.error)
            }
        }
    }
    if (confirmClear) {
        AlertDialog(
            onDismissRequest = { confirmClear = false },
            title = { Text("Alles löschen?") },
            text = { Text("Alle Inhalte werden auf allen Geräten entfernt.") },
            confirmButton = { TextButton(onClick = { vm.clearAll(); confirmClear = false }) { Text("Löschen") } },
            dismissButton = { TextButton(onClick = { confirmClear = false }) { Text("Abbrechen") } },
        )
    }
}

@Composable
fun ItemCard(
    item: Item, self: Boolean, api: Api, mask: Boolean,
    onCopy: () -> Unit, onDownload: () -> Unit, onShareApp: () -> Unit, onPublicLink: () -> Unit,
    onUnshare: () -> Unit, onEdit: (String) -> Unit, onDelete: () -> Unit,
) {
    var expanded by remember { mutableStateOf(false) }
    var revealed by remember(item.id) { mutableStateOf(false) }
    var viewer by remember { mutableStateOf(false) }
    var player by remember { mutableStateOf(false) }
    var editing by remember { mutableStateOf(false) }
    var shareMenu by remember { mutableStateOf(false) }
    val canPreview = Previews.canPreview(item)
    val hidden = mask && !revealed && item.isText && looksLikeSecret(item.text)
    if (viewer) ImageViewer(api, item, onDownload = onDownload, onClose = { viewer = false })
    if (player) MediaPlayerDialog(api, item, onClose = { player = false })
    if (editing) EditItemDialog(item, onDismiss = { editing = false }, onSave = { onEdit(it); editing = false })
    Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainer)) {
        Row(Modifier.padding(start = 12.dp, top = 12.dp, end = 6.dp, bottom = 4.dp), verticalAlignment = Alignment.Top) {
            Box(
                Modifier.size(42.dp).clip(RoundedCornerShape(10.dp)).background(MaterialTheme.colorScheme.primaryContainer)
                    .clickable(enabled = item.isVideo || item.isAudio || canPreview) { if (canPreview) viewer = true else player = true },
                contentAlignment = Alignment.Center,
            ) {
                Icon(
                    when {
                        item.isText -> Icons.Default.Notes
                        item.mime.startsWith("image/") -> Icons.Default.Image
                        item.isVideo || item.isAudio -> Icons.Default.PlayArrow
                        item.mime == "application/pdf" -> Icons.Default.PictureAsPdf
                        else -> Icons.Default.Description
                    },
                    null, tint = MaterialTheme.colorScheme.primary,
                )
            }
            Spacer(Modifier.width(12.dp))
            Column(Modifier.weight(1f)) {
                if (hidden) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text("••••••••••", color = MaterialTheme.colorScheme.onSurfaceVariant, letterSpacing = 2.sp)
                        TextButton(onClick = { revealed = true }) { Text("anzeigen") }
                    }
                } else if (item.isText) {
                    val links = remember(item.text) { findLinks(item.text) }
                    val linkColor = MaterialTheme.colorScheme.primary
                    Text(
                        remember(item.text, linkColor) { linkified(item.text, linkColor) },
                        maxLines = if (expanded) Int.MAX_VALUE else 5, overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.clickable { expanded = !expanded },
                    )
                    links.firstOrNull()?.let { LinkPreviewCard(api, it.url) }
                } else {
                    Text(item.fileName, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis)
                    when {
                        canPreview -> ImagePreview(api, item, onOpen = { viewer = true })
                        item.isVideo -> VideoThumb(api, item, onPlay = { player = true })
                        item.isAudio -> FilledTonalButton(onClick = { player = true }, modifier = Modifier.padding(top = 6.dp)) {
                            Icon(Icons.Default.PlayArrow, null, Modifier.size(18.dp)); Spacer(Modifier.width(6.dp)); Text("Abspielen")
                        }
                    }
                }
                Text(
                    listOf(
                        ago(item.created),
                        if (self) "von diesem Gerät" else if (item.deviceName.isNotBlank()) "von ${item.deviceName}" else null,
                        if (item.isText) "${item.text.length} Zeichen" else humanSize(item.size),
                        if (item.edited) "bearbeitet" else null,
                        left(item.expires),
                        if (item.shareUrl.isNotBlank()) "öffentlich" else null,
                    ).filterNotNull().joinToString(" · "),
                    style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(top = 4.dp),
                )
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                    val tint = MaterialTheme.colorScheme.onSurfaceVariant
                    if (item.isText) {
                        IconButton(onClick = onCopy) { Icon(Icons.Default.ContentCopy, "Kopieren", Modifier.size(20.dp), tint = tint) }
                    } else {
                        IconButton(onClick = onDownload) { Icon(Icons.Default.Download, "Herunterladen", Modifier.size(20.dp), tint = tint) }
                    }
                    Box {
                        IconButton(onClick = { shareMenu = true }) {
                            Icon(Icons.Default.Share, "Teilen", Modifier.size(20.dp),
                                tint = if (item.shareUrl.isNotBlank()) MaterialTheme.colorScheme.primary else tint)
                        }
                        DropdownMenu(expanded = shareMenu, onDismissRequest = { shareMenu = false }) {
                            DropdownMenuItem(text = { Text("Mit App teilen …") }, leadingIcon = { Icon(Icons.Default.Share, null) },
                                onClick = { shareMenu = false; onShareApp() })
                            DropdownMenuItem(
                                text = { Text(if (item.shareUrl.isBlank()) "Öffentlichen Link erstellen" else "Öffentlichen Link kopieren") },
                                leadingIcon = { Icon(Icons.Default.Link, null) },
                                onClick = { shareMenu = false; onPublicLink() })
                            if (item.shareUrl.isNotBlank()) {
                                DropdownMenuItem(text = { Text("Link deaktivieren") }, leadingIcon = { Icon(Icons.Default.LinkOff, null) },
                                    onClick = { shareMenu = false; onUnshare() })
                            }
                        }
                    }
                    IconButton(onClick = { if (hidden) revealed = true; editing = true }) {
                        Icon(Icons.Default.Edit, if (item.isText) "Bearbeiten" else "Umbenennen", Modifier.size(20.dp), tint = tint)
                    }
                    IconButton(onClick = onDelete) { Icon(Icons.Default.DeleteOutline, "Löschen", Modifier.size(20.dp), tint = MaterialTheme.colorScheme.error) }
                }
            }
        }
    }
}

@Composable
fun DeviceList(vm: MainViewModel) {
    if (vm.devices.isEmpty()) {
        Empty("Keine Geräte")
        return
    }
    LazyColumn(contentPadding = PaddingValues(12.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        items(vm.devices, key = { it.id }) { d ->
            val self = d.id == vm.prefs.deviceId
            Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainer)) {
                Row(Modifier.padding(14.dp), verticalAlignment = Alignment.CenterVertically) {
                    Box(Modifier.size(10.dp).clip(CircleShape).background(if (d.online) Color(0xFF1F9D55) else Color.Gray))
                    Spacer(Modifier.width(12.dp))
                    Icon(
                        when (d.platform) {
                            "android" -> Icons.Default.PhoneAndroid
                            "web" -> Icons.Default.Language
                            "windows", "linux", "darwin" -> Icons.Default.Computer
                            else -> Icons.Default.Devices
                        }, null, tint = MaterialTheme.colorScheme.primary,
                    )
                    Spacer(Modifier.width(12.dp))
                    Column(Modifier.weight(1f)) {
                        Text(d.name + if (self) "  (dieses Gerät)" else "", fontWeight = FontWeight.SemiBold)
                        Text(
                            "${platformLabel(d.platform)} · " + if (d.online) "online" else "zuletzt ${ago(d.lastSeen)}",
                            style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    if (!self) IconButton(onClick = { vm.removeDevice(d) }) { Icon(Icons.Default.Close, "Entfernen") }
                }
            }
        }
    }
}

@Composable
fun Empty(text: String) {
    Box(Modifier.fillMaxSize().padding(32.dp), contentAlignment = Alignment.Center) {
        Text(text, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = androidx.compose.ui.text.style.TextAlign.Center)
    }
}

@Composable
fun TextDialog(onDismiss: () -> Unit, onSend: (String) -> Unit) {
    var text by remember { mutableStateOf("") }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Text senden") },
        text = { OutlinedTextField(text, { text = it }, minLines = 4, modifier = Modifier.fillMaxWidth()) },
        confirmButton = {
            TextButton(onClick = { onSend(text) }, enabled = text.isNotBlank()) {
                Icon(Icons.AutoMirrored.Filled.Send, null, Modifier.size(16.dp)); Spacer(Modifier.width(6.dp)); Text("Senden")
            }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Abbrechen") } },
    )
}

@Composable
fun SettingsDialog(vm: MainViewModel, onDismiss: () -> Unit) {
    var name by remember { mutableStateOf(vm.prefs.deviceName) }
    var bg by remember { mutableStateOf(vm.prefs.backgroundSync) }
    var autoCopy by remember { mutableStateOf(vm.prefs.autoCopy) }
    var autoUpdate by remember { mutableStateOf(vm.prefs.autoUpdateCheck) }
    var mask by remember { mutableStateOf(vm.prefs.maskSecrets) }
    var confirmDisconnect by remember { mutableStateOf(false) }
    val notifPerm = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { }

    AlertDialog(
        onDismissRequest = { if (name != vm.prefs.deviceName) vm.rename(name); onDismiss() },
        title = { Text("Einstellungen") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                OutlinedTextField(name, { name = it }, label = { Text("Gerätename") }, singleLine = true)
                SwitchRow("Im Hintergrund verbunden bleiben", "Empfangener Text landet sofort in der Zwischenablage; Benachrichtigung mit „Zwischenablage senden“.", bg) {
                    bg = it
                    vm.setBackgroundSync(it)
                    if (it && Build.VERSION.SDK_INT >= 33) notifPerm.launch(Manifest.permission.POST_NOTIFICATIONS)
                }
                SwitchRow("Empfangenen Text automatisch kopieren", null, autoCopy) {
                    autoCopy = it
                    vm.prefs.autoCopy = it
                }
                Text(
                    "Tipp: Die Kachel „Zwischenablage senden“ in den Schnelleinstellungen hinzufügen. " +
                        "Aus jeder App: Teilen → „An hop senden“.",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                SwitchRow("Mögliche Passwörter verdecken", "Texte, die wie Passwörter oder Schlüssel aussehen, als •••• anzeigen", mask) {
                    mask = it
                    vm.prefs.maskSecrets = it
                    vm.maskSecrets = it
                }
                SwitchRow("Automatisch nach Updates suchen", null, autoUpdate) {
                    autoUpdate = it
                    vm.prefs.autoUpdateCheck = it
                }
                Text("Server: ${vm.prefs.server}\nVersion ${BuildConfig.VERSION_NAME}", style = MaterialTheme.typography.labelSmall)
                TextButton(onClick = { vm.checkForUpdate(true) }) { Text("Jetzt nach Updates suchen") }
                TextButton(onClick = { confirmDisconnect = true }) { Text("Verbindung trennen", color = MaterialTheme.colorScheme.error) }
            }
        },
        confirmButton = {
            TextButton(onClick = { if (name != vm.prefs.deviceName) vm.rename(name); onDismiss() }) { Text("Fertig") }
        },
    )
    if (confirmDisconnect) {
        AlertDialog(
            onDismissRequest = { confirmDisconnect = false },
            title = { Text("Verbindung trennen?") },
            text = { Text("Schlüssel und Server werden von diesem Gerät entfernt.") },
            confirmButton = { TextButton(onClick = { vm.disconnect(); confirmDisconnect = false; onDismiss() }) { Text("Trennen") } },
            dismissButton = { TextButton(onClick = { confirmDisconnect = false }) { Text("Abbrechen") } },
        )
    }
}

@Composable
fun SwitchRow(title: String, subtitle: String?, checked: Boolean, onChange: (Boolean) -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(title)
            subtitle?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
        }
        Switch(checked, onChange)
    }
}

fun platformLabel(p: String) = when (p) {
    "windows" -> "Windows"; "linux" -> "Linux"; "android" -> "Android"; "web" -> "Browser"; "darwin" -> "macOS"
    else -> p
}

fun ago(t: Instant): String {
    val s = Duration.between(t, Instant.now()).seconds
    return when {
        s < 45 -> "gerade eben"
        s < 3600 -> "vor ${s / 60} Min."
        s < 86400 -> "vor ${s / 3600} Std."
        s < 86400 * 7 -> "vor ${s / 86400} Tagen"
        else -> DateTimeFormatter.ofPattern("dd.MM.yyyy").withZone(ZoneId.systemDefault()).format(t)
    }
}

fun left(t: Instant): String {
    val s = Duration.between(Instant.now(), t).seconds
    return when {
        s > 50L * 365 * 86400 -> "wird nicht gelöscht"
        s <= 0 -> "abgelaufen"
        s < 3600 -> "noch ${maxOf(1, s / 60)} Min."
        s < 86400 * 2 -> "noch ${s / 3600} Std."
        else -> "noch ${s / 86400} Tage"
    }
}
