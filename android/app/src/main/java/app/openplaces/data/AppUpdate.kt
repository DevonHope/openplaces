package app.openplaces.data

import android.content.Context
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.os.Build
import java.io.File
import java.security.MessageDigest

/** What a downloaded update APK is, as far as the installer will care. */
data class ApkFacts(val packageName: String, val versionCode: Long, val signers: Set<String>)

/**
 * The server's hash only says the APK arrived as the server meant it. Before the installer
 * opens, the APK must also be this app (same package), signed by the same key as this copy,
 * and newer; otherwise Android refuses it anyway, every time.
 */
object AppUpdate {
    enum class Verdict { OK, UNREADABLE, OTHER_APP, OTHER_SIGNER, NOT_NEWER }

    fun verdict(apk: ApkFacts?, ours: ApkFacts): Verdict = when {
        apk == null || apk.signers.isEmpty() -> Verdict.UNREADABLE
        apk.packageName != ours.packageName -> Verdict.OTHER_APP
        apk.signers != ours.signers -> Verdict.OTHER_SIGNER
        apk.versionCode <= ours.versionCode -> Verdict.NOT_NEWER
        else -> Verdict.OK
    }

    /** What to tell the user; null for [Verdict.OK]. */
    fun message(v: Verdict): String? = when (v) {
        Verdict.OK -> null
        Verdict.UNREADABLE -> "The update could not be read as an app."
        Verdict.OTHER_APP -> "The server offers a different app, not an update of OpenPlaces."
        Verdict.OTHER_SIGNER -> "The server offers OpenPlaces signed by somebody else. Android can't install it over this copy; ask the server's owner."
        Verdict.NOT_NEWER -> "The update is not newer than this version."
    }

    /** Signed by somebody else or not this app: offering it again would fail the same way. */
    fun final(v: Verdict) = v == Verdict.OTHER_APP || v == Verdict.OTHER_SIGNER

    fun ours(context: Context): ApkFacts =
        facts(context.packageManager.getPackageInfo(context.packageName, FLAGS))!!

    fun of(context: Context, apk: File): ApkFacts? =
        context.packageManager.getPackageArchiveInfo(apk.path, FLAGS)?.let { facts(it) }

    @Suppress("DEPRECATION")
    private val FLAGS = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) PackageManager.GET_SIGNING_CERTIFICATES else PackageManager.GET_SIGNATURES

    @Suppress("DEPRECATION")
    private fun facts(info: PackageInfo): ApkFacts? {
        val certs = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) info.signingInfo?.apkContentsSigners else info.signatures
        val code = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) info.longVersionCode else info.versionCode.toLong()
        return ApkFacts(
            info.packageName ?: return null,
            code,
            certs.orEmpty().mapTo(HashSet()) { MessageDigest.getInstance("SHA-256").digest(it.toByteArray()).toHex() },
        )
    }
}
