package app.openplaces.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Visibility
import androidx.compose.material.icons.filled.VisibilityOff
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Switch
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import app.openplaces.data.Appearance
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import app.openplaces.BuildConfig

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SettingsScreen(vm: MainViewModel, onBack: () -> Unit, onOpenRegions: () -> Unit) {
    var url by rememberSaveable { mutableStateOf(vm.server?.serverUrl.orEmpty()) }
    // Not saveable: saved instance state may be written outside the app's private storage.
    var token by remember { mutableStateOf(vm.server?.token.orEmpty()) }
    var showToken by rememberSaveable { mutableStateOf(false) }
    var formError by rememberSaveable { mutableStateOf<String?>(null) }
    var confirmSignOut by rememberSaveable { mutableStateOf(false) }

    fun leave() {
        vm.clearTestResult()
        onBack()
    }
    BackHandler { leave() }

    Scaffold(
        topBar = {
            TopAppBar(title = { Text("Settings") })
        },
    ) { padding ->
        Column(
            Modifier
                .fillMaxSize()
                .padding(padding)
                .imePadding()
                .verticalScroll(rememberScrollState())
                .padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Heading("Server")
            Text(
                "The easiest way: on your OpenPlaces server's web portal choose \u201cConnect a phone\u201d " +
                    "and open the link on this phone. Or copy the address and token here.",
                style = MaterialTheme.typography.bodyMedium,
            )
            vm.server?.let { s ->
                val status = when (vm.connection) {
                    is Connection.Connected -> "Connected to ${s.host}"
                    Connection.Connecting -> "Connecting to ${s.host}…"
                    Connection.Unauthorized -> "${s.host} rejected the token"
                    Connection.Offline -> "${s.host} is unreachable"
                    is Connection.Failed -> "${s.host}: problem"
                    Connection.NotConfigured -> ""
                }
                if (status.isNotEmpty()) Text(status, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
            }
            OutlinedTextField(
                value = url,
                onValueChange = { url = it; formError = null; vm.clearTestResult() },
                label = { Text("Server address") },
                placeholder = { Text("https://maps.example.org") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Next, autoCorrectEnabled = false),
                modifier = Modifier.fillMaxWidth(),
            )
            OutlinedTextField(
                value = token,
                onValueChange = { token = it; formError = null; vm.clearTestResult() },
                label = { Text("Device token") },
                placeholder = { Text("op_…") },
                singleLine = true,
                visualTransformation = if (showToken) VisualTransformation.None else PasswordVisualTransformation(),
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = ImeAction.Done, autoCorrectEnabled = false),
                trailingIcon = {
                    IconButton(onClick = { showToken = !showToken }) {
                        Icon(
                            if (showToken) Icons.Filled.VisibilityOff else Icons.Filled.Visibility,
                            contentDescription = if (showToken) "Hide token" else "Show token",
                        )
                    }
                },
                modifier = Modifier.fillMaxWidth(),
            )
            formError?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium) }

            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                OutlinedButton(onClick = { vm.testConnection(url, token) }) { Text("Test connection") }
                Button(onClick = {
                    formError = vm.saveServer(url, token)
                    if (formError == null) leave()
                }) { Text("Save") }
            }
            when (val r = vm.testResult) {
                null -> Unit
                TestResult.Running -> Row(verticalAlignment = Alignment.CenterVertically) {
                    CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                    Spacer(Modifier.width(10.dp))
                    Text("Testing…")
                }
                is TestResult.Ok -> Text(
                    "Works: signed in as ${r.me.user}" + (r.me.tokenName?.let { " (token \u201c$it\u201d)" } ?: ""),
                    color = MaterialTheme.colorScheme.primary,
                )
                is TestResult.Error -> Text(r.message, color = MaterialTheme.colorScheme.error)
            }

            HorizontalDivider(Modifier.padding(vertical = 8.dp))
            Appearance(vm)

            if (vm.server != null || vm.hasOfflineData) {
                HorizontalDivider(Modifier.padding(vertical = 8.dp))
                Heading("Download regions")
                Text(
                    "Have your server collect everything in an area you pick, then save it on this phone to use without a connection.",
                    style = MaterialTheme.typography.bodyMedium,
                )
                OutlinedButton(onClick = {
                    vm.clearTestResult()
                    onOpenRegions()
                }) { Text("Download regions") }
            }

            if (vm.server != null) {
                HorizontalDivider(Modifier.padding(vertical = 8.dp))
                Heading("Sign out")
                Text(
                    "Forgets the server and its token, and deletes every region saved on this phone. " +
                        "To cut the phone off for good, also revoke the token on the web portal.",
                    style = MaterialTheme.typography.bodyMedium,
                )
                OutlinedButton(onClick = { confirmSignOut = true }) { Text("Sign out") }
            }

            HorizontalDivider(Modifier.padding(vertical = 8.dp))
            Heading("About")
            Text(
                "OpenPlaces ${BuildConfig.VERSION_NAME} (${BuildConfig.VERSION_CODE}). Free and open-source software. " +
                    "Tap \u24d8 on the map for the map data credits.",
                style = MaterialTheme.typography.bodyMedium,
            )
            if (vm.server != null) {
                UpdateBanner(vm)
                OutlinedButton(onClick = { vm.checkForUpdate(asked = true) }) { Text("Check for updates") }
                vm.updateCheck?.let { Text(it, style = MaterialTheme.typography.bodyMedium) }
            }
        }
    }

    if (confirmSignOut) {
        AlertDialog(
            onDismissRequest = { confirmSignOut = false },
            title = { Text("Sign out?") },
            text = { Text("This phone forgets the server address and token, and deletes all saved regions and any photos and videos still waiting to be sent.") },
            confirmButton = {
                TextButton(onClick = {
                    confirmSignOut = false
                    vm.signOut()
                    url = ""
                    token = ""
                }) { Text("Sign out") }
            },
            dismissButton = { TextButton(onClick = { confirmSignOut = false }) { Text("Cancel") } },
        )
    }
}

@Composable
private fun Heading(text: String) {
    Text(text, style = MaterialTheme.typography.titleMedium, modifier = Modifier.semantics { heading() })
}

/** Theme, colour and contrast, kept on the phone (docs/DESIGN.md "Themes"). */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun Appearance(vm: MainViewModel) {
    val a = vm.appearance
    val context = LocalContext.current
    Heading("Appearance")
    Text("Theme", style = MaterialTheme.typography.labelLarge)
    val modes = Appearance.ThemeMode.entries
    SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
        modes.forEachIndexed { i, m ->
            SegmentedButton(
                selected = a.theme == m, onClick = { vm.changeAppearance(a.copy(theme = m)) },
                shape = SegmentedButtonDefaults.itemShape(i, modes.size),
            ) { Text(m.label, maxLines = 1) }
        }
    }
    Text("Colour", style = MaterialTheme.typography.labelLarge, modifier = Modifier.padding(top = 8.dp))
    val chosen = a.colourFor(wallpaperAvailable)
    val dark = vm.darkTheme
    FlowRow(horizontalArrangement = Arrangement.spacedBy(4.dp), modifier = Modifier.selectableGroup()) {
        Appearance.colours(wallpaperAvailable).forEach { c ->
            val scheme = colorSchemeFor(ThemeChoice(c, false), dark)
            ColourSwatch(c.label, scheme.primary, scheme.onPrimary, c == chosen) { vm.changeAppearance(a.copy(colour = c)) }
        }
    }
    val high = a.contrast(deviceHighContrast(context))
    Row(
        Modifier.fillMaxWidth().heightIn(min = 56.dp).toggleable(value = high, role = Role.Switch) { vm.changeAppearance(a.copy(highContrast = it)) },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text("High contrast", style = MaterialTheme.typography.bodyLarge)
            Text(
                if (a.highContrast == null) "As the phone asks for" else "Your choice",
                style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        Switch(checked = high, onCheckedChange = null)
    }
}
