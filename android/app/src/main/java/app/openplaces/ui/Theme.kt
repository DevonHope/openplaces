package app.openplaces.ui

import android.os.Build
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext

private val Light = lightColorScheme(
    primary = Color(0xFF1A73E8),
    secondary = Color(0xFF34A853),
    tertiary = Color(0xFFE8710A),
)
private val Dark = darkColorScheme(
    primary = Color(0xFF8AB4F8),
    secondary = Color(0xFF81C995),
    tertiary = Color(0xFFFCAD70),
)

/** Material You colours on Android 12+, a plain blue scheme before that. */
@Composable
private fun scheme(dark: Boolean) = when {
    Build.VERSION.SDK_INT >= Build.VERSION_CODES.S -> {
        val ctx = LocalContext.current
        if (dark) dynamicDarkColorScheme(ctx) else dynamicLightColorScheme(ctx)
    }
    dark -> Dark
    else -> Light
}

@Composable
fun OpenPlacesTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = scheme(isSystemInDarkTheme()), content = content)
}

/**
 * For what floats over the map (search bar, chips, buttons): light over a light base map,
 * dark over a dark one, whatever the phone's theme. Sheets keep the phone's theme.
 */
@Composable
fun MapChromeTheme(darkMap: Boolean, content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = scheme(darkMap), typography = MaterialTheme.typography, content = content)
}
