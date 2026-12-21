package app.openplaces

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import app.openplaces.ui.ConnectDialog
import app.openplaces.ui.MainScreen
import app.openplaces.ui.MainViewModel
import app.openplaces.ui.OpenPlacesTheme
import app.openplaces.ui.SettingsScreen

class MainActivity : ComponentActivity() {
    private val vm: MainViewModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        if (savedInstanceState == null) handleLink(intent)
        setContent {
            OpenPlacesTheme {
                var settings by rememberSaveable { mutableStateOf(false) }
                if (settings) {
                    SettingsScreen(vm, onBack = { settings = false })
                } else {
                    MainScreen(vm, onOpenSettings = { settings = true })
                }
                ConnectDialog(vm)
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
