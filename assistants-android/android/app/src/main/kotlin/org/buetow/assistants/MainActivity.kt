package org.buetow.assistants

import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.OpenableColumns
import android.speech.SpeechRecognizer
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import java.io.File

/**
 * The app's one platform channel (lib/platform/share_intake.dart and
 * speech.dart):
 * - "initial": what the app was started with by the share sheet, once;
 * - "shared" (to Dart): a share that arrives while the app runs;
 * - "shareText": opens the share sheet with a message's text;
 * - "speechAvailable": whether the phone has a speech recogniser, asked
 *   without needing the microphone permission.
 *
 * Shared files are copied into the cache, so Dart reads plain paths and
 * the other app's temporary grant to its content:// URI may lapse.
 */
class MainActivity : FlutterActivity() {
    private var channel: MethodChannel? = null
    private var pending: Map<String, Any>? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        channel = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, CHANNEL).also {
            it.setMethodCallHandler(::onCall)
        }
        if (pending == null) pending = readShare(intent)
    }

    private fun onCall(call: MethodCall, result: MethodChannel.Result) {
        when (call.method) {
            "initial" -> {
                result.success(pending)
                pending = null
            }
            "shareText" -> {
                val send = Intent(Intent.ACTION_SEND)
                    .setType("text/plain")
                    .putExtra(Intent.EXTRA_TEXT, call.arguments as? String ?: "")
                startActivity(Intent.createChooser(send, null))
                result.success(null)
            }
            "speechAvailable" -> result.success(SpeechRecognizer.isRecognitionAvailable(this))
            else -> result.notImplemented()
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        val share = readShare(intent) ?: return
        val ch = channel
        if (ch == null) pending = share else ch.invokeMethod("shared", share)
    }

    /** {"text": …, "files": [{"path", "name", "mime"}]}, or null. */
    private fun readShare(intent: Intent?): Map<String, Any>? {
        if (intent == null) return null
        if (intent.action != Intent.ACTION_SEND && intent.action != Intent.ACTION_SEND_MULTIPLE) return null
        val text = listOfNotNull(
            intent.getStringExtra(Intent.EXTRA_SUBJECT),
            intent.getStringExtra(Intent.EXTRA_TEXT),
        ).filter { it.isNotBlank() }.distinct().joinToString("\n")
        val dir = File(cacheDir, "shared")
        // The previous share was read long ago; its copies can go.
        dir.deleteRecursively()
        dir.mkdirs()
        val files = streams(intent).mapIndexedNotNull { i, uri -> copy(uri, File(dir, "$i")) }
        if (text.isEmpty() && files.isEmpty()) return null
        return mapOf("text" to text, "files" to files)
    }

    @Suppress("DEPRECATION")
    private fun streams(intent: Intent): List<Uri> {
        if (intent.action == Intent.ACTION_SEND_MULTIPLE) {
            val list = if (Build.VERSION.SDK_INT >= 33) {
                intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java)
            } else {
                intent.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM)
            }
            return list ?: emptyList()
        }
        val one = if (Build.VERSION.SDK_INT >= 33) {
            intent.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java)
        } else {
            intent.getParcelableExtra<Uri>(Intent.EXTRA_STREAM)
        }
        return listOfNotNull(one)
    }

    /** Copies one shared file; files above the upload limit are skipped. */
    private fun copy(uri: Uri, dir: File): Map<String, String>? = try {
        val name = displayName(uri)
        if (sizeOf(uri) > MAX_BYTES) {
            null
        } else {
            dir.mkdirs()
            val target = File(dir, name)
            contentResolver.openInputStream(uri)?.use { input ->
                target.outputStream().use { input.copyTo(it) }
            }
            mapOf("path" to target.path, "name" to name, "mime" to (contentResolver.getType(uri) ?: ""))
        }
    } catch (e: Exception) {
        null // unreadable (permission gone, provider died): left out
    }

    private fun displayName(uri: Uri): String {
        contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
            if (c.moveToFirst() && !c.isNull(0)) return sanitize(c.getString(0))
        }
        return sanitize(uri.lastPathSegment ?: "shared")
    }

    private fun sizeOf(uri: Uri): Long {
        contentResolver.query(uri, arrayOf(OpenableColumns.SIZE), null, null, null)?.use { c ->
            if (c.moveToFirst() && !c.isNull(0)) return c.getLong(0)
        }
        return 0
    }

    /** A plain file name: no directories from another app's provider. */
    private fun sanitize(name: String): String =
        name.substringAfterLast('/').replace(Regex("[^A-Za-z0-9._ -]"), "_").ifBlank { "shared" }

    companion object {
        private const val CHANNEL = "org.buetow.assistants/platform"

        /** The server's upload limit (25 MB) with a little slack. */
        private const val MAX_BYTES = 26L * 1024 * 1024
    }
}
