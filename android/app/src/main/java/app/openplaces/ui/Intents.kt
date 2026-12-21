package app.openplaces.ui

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.Settings
import android.widget.Toast
import androidx.core.content.FileProvider
import app.openplaces.data.PlaceLinksText
import java.io.File

/** Hand-offs to other apps. Every one fails softly with a toast when no app can take it. */
object Intents {
    private fun start(context: Context, intent: Intent, missing: String) {
        try {
            context.startActivity(intent)
        } catch (e: ActivityNotFoundException) {
            Toast.makeText(context, missing, Toast.LENGTH_SHORT).show()
        }
    }

    fun openWeb(context: Context, url: String?) {
        if (!PlaceLinksText.isWebUrl(url)) return
        start(context, Intent(Intent.ACTION_VIEW, Uri.parse(url!!.trim())), "No browser installed.")
    }

    fun dial(context: Context, phone: String) {
        start(context, Intent(Intent.ACTION_DIAL, Uri.parse("tel:" + Uri.encode(phone))), "No phone app installed.")
    }

    fun email(context: Context, address: String) {
        start(context, Intent(Intent.ACTION_SENDTO, Uri.parse("mailto:" + Uri.encode(address, "@"))), "No e-mail app installed.")
    }

    /** Built-in routing comes later: for now the user's own navigation app gets a geo: link. */
    fun directions(context: Context, lat: Double, lon: Double, name: String) {
        start(context, Intent(Intent.ACTION_VIEW, Uri.parse(PlaceLinksText.geoUri(lat, lon, name))), "No maps or navigation app installed.")
    }

    fun share(context: Context, name: String, address: String?, lat: Double, lon: Double) {
        val send = Intent(Intent.ACTION_SEND)
            .setType("text/plain")
            .putExtra(Intent.EXTRA_SUBJECT, name)
            .putExtra(Intent.EXTRA_TEXT, PlaceLinksText.shareText(name, address, lat, lon))
        start(context, Intent.createChooser(send, "Share place"), "No app to share with.")
    }

    /** Android asks the user once to let this app install updates. */
    fun canInstallPackages(context: Context) = context.packageManager.canRequestPackageInstalls()

    fun openInstallPermissionSettings(context: Context) {
        start(
            context,
            Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:" + context.packageName)),
            "Allow OpenPlaces to install apps in Android's settings.",
        )
    }

    fun installApk(context: Context, apk: File) {
        val uri = FileProvider.getUriForFile(context, context.packageName + ".files", apk)
        val intent = Intent(Intent.ACTION_VIEW)
            .setDataAndType(uri, "application/vnd.android.package-archive")
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
        start(context, intent, "Android's package installer is not available.")
    }
}
