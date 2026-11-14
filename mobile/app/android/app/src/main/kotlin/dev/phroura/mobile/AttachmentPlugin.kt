package dev.phroura.mobile

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.graphics.Matrix
import android.media.ExifInterface
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.OpenableColumns
import io.flutter.embedding.engine.plugins.FlutterPlugin
import io.flutter.embedding.engine.plugins.activity.ActivityAware
import io.flutter.embedding.engine.plugins.activity.ActivityPluginBinding
import io.flutter.plugin.common.MethodChannel
import io.flutter.plugin.common.PluginRegistry
import java.io.File
import java.io.IOException
import java.util.concurrent.Executors
import kotlin.math.max
import kotlin.math.roundToInt

/** Intent grants only; neither camera nor media/storage permissions are used. */
class AttachmentPlugin : FlutterPlugin, ActivityAware, PluginRegistry.ActivityResultListener {
    private lateinit var context: Context
    private lateinit var channel: MethodChannel
    private val worker = Executors.newSingleThreadExecutor()
    private val main = Handler(Looper.getMainLooper())
    private var binding: ActivityPluginBinding? = null
    private var pending: MethodChannel.Result? = null
    private var limit = 0
    private val requestCode = 4703

    override fun onAttachedToEngine(binding: FlutterPlugin.FlutterPluginBinding) {
        context = binding.applicationContext
        channel = MethodChannel(binding.binaryMessenger, "dev.phroura.mobile/attachments")
        channel.setMethodCallHandler { call, result ->
            when (call.method) {
                "files" -> {
                    val activity = this.binding?.activity
                    if (activity == null || pending != null) {
                        result.error("unavailable", null, null)
                    } else {
                        limit = (call.argument<Int>("limit") ?: 0).coerceIn(0, 20)
                        if (limit == 0) { result.success(emptyList<Any>()) }
                        else {
                            pending = result
                            try {
                                activity.startActivityForResult(Intent(Intent.ACTION_OPEN_DOCUMENT).apply {
                                    type = "*/*"
                                    addCategory(Intent.CATEGORY_OPENABLE)
                                    putExtra(Intent.EXTRA_ALLOW_MULTIPLE, limit > 1)
                                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                }, requestCode)
                            } catch (_: Exception) {
                                pending = null
                                result.error("unavailable", null, null)
                            }
                        }
                    }
                }
                "encode" -> {
                    val path = call.argument<String>("path")
                    if (path == null) { result.error("unreadable", null, null) }
                    else worker.execute {
                        try {
                            val encoded = encode(File(path))
                            main.post { result.success(encoded) }
                        } catch (_: Exception) { main.post { result.error("unreadable", null, null) } }
                        catch (_: OutOfMemoryError) { main.post { result.error("unreadable", null, null) } }
                    }
                }
                else -> result.notImplemented()
            }
        }
    }

    private fun cacheFile(suffix: String): File {
        val dir = File(context.cacheDir, "attachments")
        if (!dir.isDirectory && !dir.mkdirs()) throw IOException("cache unavailable")
        return File.createTempFile("attachment-", suffix, dir)
    }

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?): Boolean {
        if (requestCode != this.requestCode) return false
        val result = pending ?: return true
        pending = null
        if (resultCode != Activity.RESULT_OK || data == null) { result.success(emptyList<Any>()); return true }
        val uris = mutableListOf<Uri>()
        val clips = data.clipData
        if (clips != null) {
            for (i in 0 until minOf(clips.itemCount, limit)) uris.add(clips.getItemAt(i).uri)
        } else data.data?.let { uris.add(it) }
        worker.execute {
            val copies = mutableListOf<File>()
            try {
                val rows = uris.map { uri ->
                    var name = "file"
                    context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
                        if (cursor.moveToFirst()) {
                            val column = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                            if (column >= 0) name = cursor.getString(column) ?: "file"
                        }
                    }
                    val copy = cacheFile(".bin")
                    copies.add(copy)
                    val input = context.contentResolver.openInputStream(uri) ?: throw IOException("unreadable")
                    input.use { source -> copy.outputStream().use { dest -> source.copyTo(dest, 64 * 1024) } }
                    mapOf("path" to copy.path, "name" to name, "size" to copy.length())
                }
                main.post { result.success(rows) }
            } catch (_: Exception) {
                copies.forEach { it.delete() }
                main.post { result.error("unreadable", null, null) }
            }
        }
        return true
    }

    private fun encode(source: File): Map<String, Any> {
        var bitmap: Bitmap? = null
        var output: File? = null
        try {
            val decoded = if (Build.VERSION.SDK_INT >= 28) {
                ImageDecoder.decodeBitmap(ImageDecoder.createSource(source)) { decoder, info, _ ->
                    decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
                    val longest = max(info.size.width, info.size.height)
                    if (longest > 2048) {
                        val scale = 2048.0 / longest
                        decoder.setTargetSize(max(1, (info.size.width * scale).roundToInt()),
                            max(1, (info.size.height * scale).roundToInt()))
                    }
                }
            } else {
                val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                BitmapFactory.decodeFile(source.path, bounds)
                if (bounds.outWidth <= 0 || bounds.outHeight <= 0) throw IOException("unreadable")
                var sample = 1
                while (max(bounds.outWidth, bounds.outHeight) / (sample * 2) >= 2048) sample *= 2
                BitmapFactory.decodeFile(source.path, BitmapFactory.Options().apply { inSampleSize = sample })
                    ?: throw IOException("unreadable")
            }
            bitmap = decoded
            if (Build.VERSION.SDK_INT < 28) {
                val orientation = try {
                    ExifInterface(source.path).getAttributeInt(ExifInterface.TAG_ORIENTATION, ExifInterface.ORIENTATION_NORMAL)
                } catch (_: IOException) { ExifInterface.ORIENTATION_NORMAL }
                val matrix = Matrix().apply {
                    when (orientation) {
                        ExifInterface.ORIENTATION_FLIP_HORIZONTAL -> setScale(-1f, 1f)
                        ExifInterface.ORIENTATION_ROTATE_180 -> setRotate(180f)
                        ExifInterface.ORIENTATION_FLIP_VERTICAL -> setScale(1f, -1f)
                        ExifInterface.ORIENTATION_TRANSPOSE -> { setRotate(90f); postScale(-1f, 1f) }
                        ExifInterface.ORIENTATION_ROTATE_90 -> setRotate(90f)
                        ExifInterface.ORIENTATION_TRANSVERSE -> { setRotate(-90f); postScale(-1f, 1f) }
                        ExifInterface.ORIENTATION_ROTATE_270 -> setRotate(-90f)
                    }
                }
                if (!matrix.isIdentity) {
                    val oriented = Bitmap.createBitmap(decoded, 0, 0, decoded.width, decoded.height, matrix, true)
                    if (oriented !== decoded) decoded.recycle()
                    bitmap = oriented
                }
            }
            val oriented = bitmap ?: throw IOException("unreadable")
            val longest = max(oriented.width, oriented.height)
            if (longest > 2048) {
                val scale = 2048.0 / longest
                val scaled = Bitmap.createScaledBitmap(oriented, max(1, (oriented.width * scale).roundToInt()),
                    max(1, (oriented.height * scale).roundToInt()), true)
                if (scaled !== oriented) oriented.recycle()
                bitmap = scaled
            }
            val target = cacheFile(".jpg")
            output = target
            target.outputStream().use { stream ->
                if (bitmap?.compress(Bitmap.CompressFormat.JPEG, 85, stream) != true) throw IOException("unreadable")
            }
            // Bitmap.compress writes fresh pixels; no EXIF/XMP is copied.
            return mapOf("path" to target.path, "size" to target.length())
        } catch (e: Throwable) {
            output?.delete()
            throw e
        } finally { bitmap?.recycle() }
    }

    override fun onAttachedToActivity(binding: ActivityPluginBinding) {
        this.binding = binding
        binding.addActivityResultListener(this)
    }
    override fun onDetachedFromActivity() {
        binding?.removeActivityResultListener(this)
        binding = null
        pending?.error("unavailable", null, null)
        pending = null
    }
    // Keep the pending intent result across a configuration change.
    override fun onDetachedFromActivityForConfigChanges() {
        binding?.removeActivityResultListener(this)
        binding = null
    }
    override fun onReattachedToActivityForConfigChanges(binding: ActivityPluginBinding) = onAttachedToActivity(binding)
    override fun onDetachedFromEngine(binding: FlutterPlugin.FlutterPluginBinding) {
        channel.setMethodCallHandler(null)
        worker.shutdown()
    }
}
