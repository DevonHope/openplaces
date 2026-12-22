package app.openplaces

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import androidx.compose.runtime.getValue
import androidx.compose.runtime.SideEffect
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.core.view.WindowCompat
import app.openplaces.data.BaseMaps
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import app.openplaces.ui.AddRegionScreen
import app.openplaces.ui.ConnectDialog
import app.openplaces.ui.ListsScreen
import app.openplaces.ui.RegionsScreen
import app.openplaces.ui.MainScreen
import app.openplaces.ui.MainViewModel
import app.openplaces.ui.OpenPlacesTheme
import app.openplaces.ui.SettingsScreen

private enum class Screen { Map, Settings, Regions, AddRegion, Lists }

class MainActivity : ComponentActivity() {
    private val vm: MainViewModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        if (savedInstanceState == null) handleLink(intent)
        setContent {
            OpenPlacesTheme {
                var screen by rememberSaveable { mutableStateOf(Screen.Map) }
                when (screen) {
                    Screen.Map -> MainScreen(vm, onOpenSettings = { screen = Screen.Settings }, onOpenLists = { screen = Screen.Lists })
                    Screen.Settings -> SettingsScreen(vm, onBack = { screen = Screen.Map }, onOpenRegions = { screen = Screen.Regions })
                    Screen.Regions -> RegionsScreen(vm, onBack = { screen = Screen.Settings }, onAdd = { screen = Screen.AddRegion })
                    Screen.AddRegion -> AddRegionScreen(vm, onDone = { screen = Screen.Regions })
                    Screen.Lists -> ListsScreen(vm, onBack = { screen = Screen.Map }, onShow = { item ->
                        screen = Screen.Map
                        vm.openSaved(item)
                    })
                }
                ConnectDialog(vm)
                // Status and navigation bar icons readable: by the base map on the map screen
                // (light map → dark icons), by the theme elsewhere.
                val darkTheme = isSystemInDarkTheme()
                val darkIcons = if (screen == Screen.Map) !BaseMaps.isDark(vm.styleUrl) else !darkTheme
                SideEffect {
                    WindowCompat.getInsetsController(window, window.decorView).apply {
                        isAppearanceLightStatusBars = darkIcons
                        isAppearanceLightNavigationBars = darkIcons
                    }
                }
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
