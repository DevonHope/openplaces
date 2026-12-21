package app.openplaces.media

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.graphics.Matrix
import android.media.MediaMetadataRetriever
import android.net.Uri
import android.os.Build
import androidx.exifinterface.media.ExifInterface
import app.openplaces.data.PhotoSize
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.UUID

/** A file ready to upload, in app-private storage. */
data class PreparedFile(val file: File, val isVideo: Boolean)

/**
 * Gets picked or captured media ready for upload. Photos (HEIC included) are decoded, scaled
 * to at most 2560 px and written as new JPEGs, so no EXIF (location, device) goes along.
 * Videos are copied as they are: the server rewrites them without location or device names.
 */
object MediaPrep {
    fun uploadsDir(context: Context) = File(context.filesDir, "uploads").apply { mkdirs() }

    fun prepare(context: Context, uri: Uri): PreparedFile {
        val type = context.contentResolver.getType(uri).orEmpty()
        return if (type.startsWith("video/")) copyVideo(context, uri, type) else PreparedFile(photo(context, uri), false)
    }

    private fun copyVideo(context: Context, uri: Uri, type: String): PreparedFile {
        val ext = when (type) {
            "video/quicktime" -> "mov"
            "video/webm" -> "webm"
            else -> "mp4"
        }
        val out = File(uploadsDir(context), "${UUID.randomUUID()}.$ext")
        context.contentResolver.openInputStream(uri)?.use { input -> out.outputStream().use { input.copyTo(it) } }
            ?: error("Can't read the video.")
        return PreparedFile(out, true)
    }

    private fun photo(context: Context, uri: Uri): File {
        val bitmap = decodeScaled(context, uri)
        val out = File(uploadsDir(context), "${UUID.randomUUID()}.jpg")
        out.outputStream().use { bitmap.compress(Bitmap.CompressFormat.JPEG, PhotoSize.JPEG_QUALITY, it) }
        bitmap.recycle()
        return out
    }

    private fun decodeScaled(context: Context, uri: Uri): Bitmap {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            // ImageDecoder reads HEIC and applies the EXIF orientation itself.
            val source = ImageDecoder.createSource(context.contentResolver, uri)
            return ImageDecoder.decodeBitmap(source) { decoder, info, _ ->
                val (w, h) = PhotoSize.scaled(info.size.width, info.size.height)
                decoder.setTargetSize(w, h)
                decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            }
        }
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        context.contentResolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
        val opts = BitmapFactory.Options().apply { inSampleSize = PhotoSize.sampleSize(bounds.outWidth, bounds.outHeight) }
        val decoded = context.contentResolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, opts) }
            ?: error("Can't read the photo.")
        val (w, h) = PhotoSize.scaled(decoded.width, decoded.height)
        val scaled = if (w != decoded.width) Bitmap.createScaledBitmap(decoded, w, h, true).also { decoded.recycle() } else decoded
        val rotation = context.contentResolver.openInputStream(uri)?.use {
            ExifInterface(it).rotationDegrees
        } ?: 0
        if (rotation == 0) return scaled
        val m = Matrix().apply { postRotate(rotation.toFloat()) }
        return Bitmap.createBitmap(scaled, 0, 0, scaled.width, scaled.height, m, true).also { if (it !== scaled) scaled.recycle() }
    }

    /** A preview frame of a video, as a JPEG of at most 960 px and 1 MiB, or null. */
    fun videoFrame(file: File): ByteArray? {
        val r = MediaMetadataRetriever()
        return try {
            r.setDataSource(file.path)
            val frame = r.getFrameAtTime(1_000_000, MediaMetadataRetriever.OPTION_CLOSEST_SYNC) ?: return null
            val (w, h) = PhotoSize.scaled(frame.width, frame.height, 960)
            val small = if (w != frame.width) Bitmap.createScaledBitmap(frame, w, h, true) else frame
            var quality = 85
            var bytes: ByteArray
            do {
                val out = ByteArrayOutputStream()
                small.compress(Bitmap.CompressFormat.JPEG, quality, out)
                bytes = out.toByteArray()
                quality -= 15
            } while (bytes.size > 1_048_576 && quality > 20)
            bytes.takeIf { it.size <= 1_048_576 }
        } catch (e: RuntimeException) {
            null
        } finally {
            r.release()
        }
    }
}
