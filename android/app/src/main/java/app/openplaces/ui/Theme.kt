package app.openplaces.ui

import android.app.UiModeManager
import android.content.Context
import android.os.Build
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.sp
import app.openplaces.data.Appearance

/** Wallpaper colours exist from Android 12. */
val wallpaperAvailable get() = Build.VERSION.SDK_INT >= Build.VERSION_CODES.S

/** What the phone asks for: Android 14's contrast setting; off before that. */
fun deviceHighContrast(context: Context): Boolean {
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.UPSIDE_DOWN_CAKE) return false
    val ui = context.getSystemService(Context.UI_MODE_SERVICE) as? UiModeManager ?: return false
    return Appearance.deviceHigh(ui.contrast)
}

/** The resolved appearance, for what draws in another tone than the screen (the map's buttons). */
data class ThemeChoice(val colour: Appearance.Colour, val highContrast: Boolean)

private val LocalThemeChoice = staticCompositionLocalOf { ThemeChoice(Appearance.Colour.TEAL, false) }

/**
 * Wallpaper colours made stronger for high contrast: second-line text and edges as strong as
 * the text itself (the generated palettes have their own contrast variants).
 */
fun ColorScheme.withHighContrast(): ColorScheme =
    copy(onSurfaceVariant = onSurface, outline = onSurface, outlineVariant = onSurfaceVariant, onBackground = onSurface)

@Composable
fun colorSchemeFor(choice: ThemeChoice, dark: Boolean): ColorScheme {
    val c = choice.colour
    if (c == Appearance.Colour.WALLPAPER && Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
        val ctx = LocalContext.current
        val s = if (dark) dynamicDarkColorScheme(ctx) else dynamicLightColorScheme(ctx)
        return if (choice.highContrast) s.withHighContrast() else s
    }
    return palette(c).scheme(dark, choice.highContrast)
}

fun palette(c: Appearance.Colour): Palette = when (c) {
    Appearance.Colour.WALLPAPER, Appearance.Colour.TEAL -> Palette.TEAL
    Appearance.Colour.BLUE -> Palette.BLUE
    Appearance.Colour.VIOLET -> Palette.VIOLET
    Appearance.Colour.SUNSET -> Palette.SUNSET
    Appearance.Colour.GRAPHITE -> Palette.GRAPHITE
}

fun Palette.scheme(night: Boolean, highContrast: Boolean): ColorScheme = when {
    night && highContrast -> darkContrast
    night -> dark
    highContrast -> lightContrast
    else -> light
}

/** docs/DESIGN.md: nothing smaller than 12 sp (Material's smallest label is 11). */
private val AppTypography = Typography().let { t -> t.copy(labelSmall = t.labelSmall.copy(fontSize = 12.sp, lineHeight = 16.sp)) }

@Composable
fun OpenPlacesTheme(choice: ThemeChoice, dark: Boolean, content: @Composable () -> Unit) {
    CompositionLocalProvider(LocalThemeChoice provides choice) {
        MaterialTheme(colorScheme = colorSchemeFor(choice, dark), typography = AppTypography, content = content)
    }
}

/**
 * For what floats over the map (search bar, chips, buttons): light over a light look, dark
 * over a dark one, whatever the phone's theme, in the chosen colours. Sheets keep the theme.
 */
@Composable
fun MapChromeTheme(darkMap: Boolean, content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = colorSchemeFor(LocalThemeChoice.current, darkMap), typography = MaterialTheme.typography, content = content)
}
