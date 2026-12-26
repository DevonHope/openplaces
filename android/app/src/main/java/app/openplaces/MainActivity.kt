package app.openplaces

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.launch
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Bookmarks
import androidx.compose.material.icons.outlined.Directions
import androidx.compose.material.icons.outlined.Explore
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material.icons.rounded.Bookmarks
import androidx.compose.material.icons.rounded.Directions
import androidx.compose.material.icons.rounded.Explore
import androidx.compose.material.icons.rounded.Settings
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationRail
import androidx.compose.material3.NavigationRailItem
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.material3.Text
import androidx.core.view.WindowCompat
import app.openplaces.ui.AddRegionScreen
import app.openplaces.ui.ConnectDialog
import app.openplaces.ui.ListsScreen
import app.openplaces.ui.MainScreen
import app.openplaces.ui.MainViewModel
import app.openplaces.ui.OpenPlacesTheme
import app.openplaces.ui.RegionsScreen
import app.openplaces.ui.SettingsScreen
import app.openplaces.ui.ThemeChoice
import app.openplaces.ui.deviceHighContrast
import app.openplaces.ui.wallpaperAvailable

/** The four places to go (docs/DESIGN.md), always in this order. */
private enum class Dest(val label: String, val on: ImageVector, val off: ImageVector) {
    EXPLORE("Explore", Icons.Rounded.Explore, Icons.Outlined.Explore),
    DIRECTIONS("Directions", Icons.Rounded.Directions, Icons.Outlined.Directions),
    SAVED("Saved", Icons.Rounded.Bookmarks, Icons.Outlined.Bookmarks),
    SETTINGS("Settings", Icons.Rounded.Settings, Icons.Outlined.Settings),
}

/** Explore and Directions share the map; Saved and Settings are screens of their own. */
private enum class Tab { MAP, SAVED, SETTINGS }

private enum class Sub { NONE, REGIONS, ADD_REGION }

/**
 * Where Back from a detail leads when another destination opened it (Saved): there, until that
 * detail closes some other way (a tap on the map, Directions), then nowhere. A detail that
 * loads first counts once it shows.
 */
internal data class BackTo<T>(val to: T? = null, private val shown: Boolean = false) {
    fun detail(open: Boolean): BackTo<T> = when {
        open -> copy(shown = to != null)
        shown -> BackTo()
        else -> this
    }
}

class MainActivity : ComponentActivity() {
    private val vm: MainViewModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        if (savedInstanceState == null) handleLink(intent)
        // While the app is in front: the copy of all places and region maps follow Wi-Fi.
        lifecycleScope.launch { repeatOnLifecycle(Lifecycle.State.STARTED) { vm.whileInFront() } }
        setContent {
            val systemDark = isSystemInDarkTheme()
            SideEffect { vm.systemDark = systemDark }
            val a = vm.appearance
            val choice = ThemeChoice(a.colourFor(wallpaperAvailable), a.contrast(deviceHighContrast(LocalContext.current)))
            val dark = a.dark(systemDark)
            OpenPlacesTheme(choice, dark) { App(dark) }
        }
    }

    @Composable
    private fun App(dark: Boolean) {
        var tab by rememberSaveable { mutableStateOf(Tab.MAP) }
        var sub by rememberSaveable { mutableStateOf(Sub.NONE) }
        // A detail opened from Saved: Back from it leads to Saved again.
        var back by remember { mutableStateOf(BackTo<Tab>()) }
        // Which detail shows: one replacing another counts as shown, not as closed.
        val detail: Any? = vm.sheet?.summary?.id ?: vm.addressSheet?.let { it.lat to it.lon } ?: if (vm.transitOverlay.showing) "transit" else null
        LaunchedEffect(detail) { back = back.detail(detail != null) }
        var savedStart by remember { mutableIntStateOf(0) }
        val d = vm.directions
        val following = d.following != null
        val current = when (tab) {
            Tab.MAP -> if (d.open || following) Dest.DIRECTIONS else Dest.EXPLORE
            Tab.SAVED -> Dest.SAVED
            Tab.SETTINGS -> Dest.SETTINGS
        }

        fun go(dest: Dest) {
            back = BackTo()
            when (dest) {
                // Tapping the current entry goes to its start.
                Dest.EXPLORE -> if (current == Dest.EXPLORE) vm.exploreStart() else {
                    tab = Tab.MAP
                    if (d.open) d.close()
                }
                Dest.DIRECTIONS -> {
                    tab = Tab.MAP
                    if (!d.open) vm.openDirections(null) else d.collapsed = false
                }
                Dest.SAVED -> if (tab == Tab.SAVED) savedStart++ else tab = Tab.SAVED
                Dest.SETTINGS -> { tab = Tab.SETTINGS; sub = Sub.NONE }
            }
        }

        val width = LocalConfiguration.current.screenWidthDp
        val rail = width >= 600
        val screen: @Composable () -> Unit = {
            when (tab) {
                Tab.MAP -> MainScreen(
                    vm, wide = width >= 840,
                    onOpenSettings = { go(Dest.SETTINGS) },
                    onDetailClosed = { back.to?.let { tab = it }; back = BackTo() },
                )
                Tab.SAVED -> ListsScreen(
                    vm, startKey = savedStart,
                    onBack = { tab = Tab.MAP },
                    onShow = { item ->
                        back = BackTo(Tab.SAVED)
                        tab = Tab.MAP
                        if (d.open) d.close()
                        vm.clearSearch()
                        vm.openSaved(item)
                    },
                )
                Tab.SETTINGS -> when (sub) {
                    Sub.NONE -> SettingsScreen(vm, onBack = { tab = Tab.MAP }, onOpenRegions = { sub = Sub.REGIONS })
                    Sub.REGIONS -> RegionsScreen(vm, onBack = { sub = Sub.NONE }, onAdd = { sub = Sub.ADD_REGION })
                    Sub.ADD_REGION -> AddRegionScreen(vm, onDone = { sub = Sub.REGIONS })
                }
            }
        }

        // While following a route the bar is hidden. The screen has one place in the layout
        // whatever shows around it, so the map is not rebuilt when the bar comes or goes.
        val bar = !following && !rail
        Row(Modifier.fillMaxSize()) {
            if (rail && !following) NavigationRail {
                Dest.entries.forEach { dest ->
                    NavigationRailItem(
                        selected = current == dest, onClick = { go(dest) }, enabled = dest != Dest.DIRECTIONS || d.available,
                        icon = { Icon(if (current == dest) dest.on else dest.off, contentDescription = null) },
                        label = { Text(dest.label) },
                    )
                }
            }
            Column(Modifier.weight(1f).fillMaxSize()) {
                Box(Modifier.weight(1f).fillMaxWidth().then(if (bar) Modifier.consumeWindowInsets(WindowInsets.navigationBars) else Modifier)) { screen() }
                if (bar) NavigationBar {
                    Dest.entries.forEach { dest ->
                        NavigationBarItem(
                            selected = current == dest, onClick = { go(dest) }, enabled = dest != Dest.DIRECTIONS || d.available,
                            icon = { Icon(if (current == dest) dest.on else dest.off, contentDescription = null) },
                            label = { Text(dest.label) },
                        )
                    }
                }
            }
        }
        ConnectDialog(vm)

        // Bar icons readable: the status bar by the look on the map, by the theme elsewhere; the
        // navigation bar by the bottom bar's theme, or by the look where the map reaches it.
        val mapDark = vm.look.dark
        val statusDark = if (tab == Tab.MAP) mapDark else dark
        val navDark = if (tab == Tab.MAP && (following || rail)) mapDark else dark
        SideEffect {
            WindowCompat.getInsetsController(window, window.decorView).apply {
                isAppearanceLightStatusBars = !statusDark
                isAppearanceLightNavigationBars = !navDark
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handleLink(intent)
    }

    /** `openplaces://connect?server=…&token=…`: the ViewModel asks the user before saving it. */
    private fun handleLink(intent: Intent?) {
        val data = intent?.data ?: return
        if (intent.action != Intent.ACTION_VIEW || data.scheme != "openplaces") return
        vm.onConnectLink(data.toString())
        // Don't act on the same link again if the activity is ever recreated from this intent.
        setIntent(Intent(this, MainActivity::class.java))
    }
}
