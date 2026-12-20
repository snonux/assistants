package org.buetow.assistants

import android.content.Context
import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.net.ConnectivityManager
import android.net.Network
import android.net.Uri
import android.os.Build
import android.provider.OpenableColumns
import android.speech.SpeechRecognizer
import android.speech.tts.TextToSpeech
import androidx.core.content.FileProvider
import io.flutter.embedding.android.FlutterFragmentActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import java.io.File

/**
 * The app's one platform channel (lib/platform/share_intake.dart and
 * speech.dart):
 * - "initial": what the app was started with by the share sheet, once;
 * - "shared" (to Dart): a share that arrives while the app runs;
 * - "shareText": opens the share sheet with a text (a message, a link):
 *   the text itself, or {"text", "subject"};
 * - "shareFile": {"name", "mime", "bytes", "subject"}: the share sheet
 *   with a file (an exported chat, a picture), handed out through
 *   [ShareFileProvider] from the cache;
 * - "speechAvailable": whether the phone has a speech recogniser, asked
 *   without needing the microphone permission;
 * - "secure": true or false, FLAG_SECURE of the window
 *   (lib/platform/screen_privacy.dart): set while a temporary chat is
 *   on screen, so that no screenshot and no app switcher card shows it.
 *
 * A second channel (lib/platform/tts.dart) is for reading aloud:
 * - "available": whether a text-to-speech engine is installed;
 * - "focus" and "abandon": audio focus while the app speaks;
 * - "focusLost" (to Dart): another app took the audio, a call came in.
 *
 * A third (lib/platform/network_watch.dart) tells the app when the
 * phone gets a network, so that queued messages are tried at once:
 * "watch" starts listening, "available" (to Dart) is the news.
 *
 * A fourth (lib/platform/notification_gate.dart) is the activity's side
 * of the "new answers" notifications (the notifications themselves are
 * the answer_notify plugin's, which also works without an activity):
 * - "request": asks for the permission to show notifications (Android
 *   13 and later; granted without asking before); answers whether the
 *   app has it;
 * - "initial": the {"bot", "chat"} of the notification the app was
 *   started by, once;
 * - "open" (to Dart): the same for a tap while the app runs.
 *
 * Shared files are copied into the cache, so Dart reads plain paths and
 * the other app's temporary grant to its content:// URI may lapse.
 */
class MainActivity : FlutterFragmentActivity() {
    private var channel: MethodChannel? = null
    private var pending: Map<String, Any>? = null
    private var ttsChannel: MethodChannel? = null
    private var focusRequest: Any? = null
    private var networkChannel: MethodChannel? = null
    private var networkCallback: ConnectivityManager.NetworkCallback? = null
    private var notifyChannel: MethodChannel? = null
    private var pendingOpen: Map<String, String>? = null

    /**
     * Dart has asked for "initial", so somebody listens for "open".
     * Before that a tap is kept for "initial": Android hands a tap to an
     * activity it has just recreated (the process was gone, the task was
     * not) through onNewIntent, when the channel exists and Dart does
     * not run yet, and a message sent then would reach nobody.
     */
    private var openListening = false
    private var permissionResult: MethodChannel.Result? = null

    /** Losing the audio to another app, for good or for a moment, stops the reading. */
    private val focusListener = AudioManager.OnAudioFocusChangeListener { change ->
        if (change == AudioManager.AUDIOFOCUS_LOSS || change == AudioManager.AUDIOFOCUS_LOSS_TRANSIENT) {
            ttsChannel?.invokeMethod("focusLost", null)
        }
    }

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        channel = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, CHANNEL).also {
            it.setMethodCallHandler(::onCall)
        }
        ttsChannel = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, TTS_CHANNEL).also {
            it.setMethodCallHandler(::onTtsCall)
        }
        networkChannel = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, NETWORK_CHANNEL).also {
            it.setMethodCallHandler { call, result ->
                if (call.method == "watch") {
                    watchNetwork()
                    result.success(null)
                } else {
                    result.notImplemented()
                }
            }
        }
        notifyChannel = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, NOTIFY_CHANNEL).also {
            it.setMethodCallHandler(::onNotifyCall)
        }
        val approval = MethodChannel(flutterEngine.dartExecutor.binaryMessenger, ApprovalPush.CHANNEL)
        approval.setMethodCallHandler { call, result -> ApprovalPush.handle(this, call, result) }
        ApprovalPush.changed = { runOnUiThread { approval.invokeMethod("changed", null) } }
        if (pending == null) pending = readShare(intent)
        if (pendingOpen == null) pendingOpen = readOpen(intent)
    }

    private fun onNotifyCall(call: MethodCall, result: MethodChannel.Result) {
        when (call.method) {
            "request" -> requestNotifications(result)
            "initial" -> {
                openListening = true
                result.success(pendingOpen)
                pendingOpen = null
            }
            else -> result.notImplemented()
        }
    }

    /**
     * The system's question, once per call. After a second "Don't
     * allow" Android answers "denied" without asking again: the app
     * then says where the permission can be given.
     */
    private fun requestNotifications(result: MethodChannel.Result) {
        if (Build.VERSION.SDK_INT < 33 ||
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
        ) {
            result.success(true)
            return
        }
        permissionResult?.success(false) // a question still open is over
        permissionResult = result
        requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), NOTIFY_REQUEST)
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode != NOTIFY_REQUEST) return
        permissionResult?.success(grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED)
        permissionResult = null
    }

    /** {"bot", "chat"} of a tapped notification's intent, or null. */
    private fun readOpen(intent: Intent?): Map<String, String>? {
        if (intent?.action == ApprovalPush.ACTION) return mapOf("approval" to "pending")
        if (intent?.action != ACTION_OPEN) return null
        val bot = intent.getStringExtra("bot") ?: return null
        return mapOf("bot" to bot, "chat" to (intent.getStringExtra("chat") ?: ""))
    }

    /** Reports every network that becomes the default one, on the UI thread. */
    private fun watchNetwork() {
        if (networkCallback != null) return
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                runOnUiThread { networkChannel?.invokeMethod("available", null) }
            }
        }
        try {
            (getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager)
                .registerDefaultNetworkCallback(callback)
            networkCallback = callback
        } catch (e: Exception) {
            // Without it the queue is retried on its timer only.
        }
    }

    override fun onResume() {
        super.onResume()
        ApprovalPush.visible = true
        ApprovalPush.clearNote(this)
    }

    override fun onPause() {
        ApprovalPush.visible = false
        super.onPause()
    }

    override fun onDestroy() {
        ApprovalPush.changed = null
        networkCallback?.let {
            try {
                (getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager).unregisterNetworkCallback(it)
            } catch (e: Exception) {
                // Already gone.
            }
        }
        networkCallback = null
        super.onDestroy()
    }

    private fun onTtsCall(call: MethodCall, result: MethodChannel.Result) {
        when (call.method) {
            "available" -> result.success(ttsAvailable())
            "focus" -> result.success(requestFocus())
            "abandon" -> {
                abandonFocus()
                result.success(null)
            }
            else -> result.notImplemented()
        }
    }

    /** An engine is installed (the manifest's <queries> lets the app see it). */
    private fun ttsAvailable(): Boolean = packageManager
        .queryIntentServices(Intent(TextToSpeech.Engine.INTENT_ACTION_TTS_SERVICE), 0).isNotEmpty()

    /** Before Android 8 there is no focus request object: the app just speaks. */
    private fun requestFocus(): Boolean {
        if (Build.VERSION.SDK_INT < 26) return true
        val audio = getSystemService(Context.AUDIO_SERVICE) as AudioManager
        abandonFocus()
        val attributes = AudioAttributes.Builder()
            .setUsage(AudioAttributes.USAGE_ASSISTANT)
            .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
            .build()
        val request = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT_MAY_DUCK)
            .setAudioAttributes(attributes)
            .setOnAudioFocusChangeListener(focusListener)
            .build()
        focusRequest = request
        return audio.requestAudioFocus(request) == AudioManager.AUDIOFOCUS_REQUEST_GRANTED
    }

    private fun abandonFocus() {
        val request = focusRequest ?: return
        focusRequest = null
        if (Build.VERSION.SDK_INT < 26) return
        (getSystemService(Context.AUDIO_SERVICE) as AudioManager).abandonAudioFocusRequest(request as AudioFocusRequest)
    }

    /** The share sheet for [send], with a subject for mail apps. */
    private fun share(send: Intent, subject: String?) {
        if (!subject.isNullOrBlank()) send.putExtra(Intent.EXTRA_SUBJECT, subject)
        startActivity(Intent.createChooser(send, null))
    }

    /**
     * Writes the file into the cache and shares its content:// address.
     * The last share's file can go by then.
     */
    private fun shareFile(call: MethodCall) {
        val dir = File(cacheDir, "share_out")
        dir.deleteRecursively()
        dir.mkdirs()
        val file = File(dir, sanitize(call.argument<String>("name") ?: "file"))
        file.writeBytes(call.argument<ByteArray>("bytes") ?: ByteArray(0))
        val uri = FileProvider.getUriForFile(this, "$packageName.share", file)
        val send = Intent(Intent.ACTION_SEND)
            .setType(call.argument<String>("mime") ?: "application/octet-stream")
            .putExtra(Intent.EXTRA_STREAM, uri)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        // Lets the chooser show a preview of what it is about to send.
        send.clipData = android.content.ClipData.newRawUri(file.name, uri)
        share(send, call.argument<String>("subject"))
    }

    private fun onCall(call: MethodCall, result: MethodChannel.Result) {
        when (call.method) {
            "initial" -> {
                result.success(pending)
                pending = null
            }
            "shareText" -> {
                val text = call.arguments as? String ?: call.argument<String>("text") ?: ""
                val subject = if (call.arguments is Map<*, *>) call.argument<String>("subject") else null
                share(Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, text), subject)
                result.success(null)
            }
            "shareFile" -> try {
                shareFile(call)
                result.success(null)
            } catch (e: Exception) {
                result.error("share_failed", e.message, null)
            }
            "speechAvailable" -> result.success(SpeechRecognizer.isRecognitionAvailable(this))
            "appVersion" -> {
                @Suppress("DEPRECATION")
                val info = packageManager.getPackageInfo(packageName, 0)
                result.success(info.versionName)
            }
            "secure" -> {
                // A temporary chat is on screen (or no longer): no
                // screenshots, and a blank card in the app switcher.
                val flag = android.view.WindowManager.LayoutParams.FLAG_SECURE
                if (call.arguments == true) window.addFlags(flag) else window.clearFlags(flag)
                result.success(null)
            }
            else -> result.notImplemented()
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        readOpen(intent)?.let { open ->
            val ch = notifyChannel
            if (ch == null || !openListening) pendingOpen = open else ch.invokeMethod("open", open)
            return
        }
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
        private const val TTS_CHANNEL = "org.buetow.assistants/tts"
        private const val NETWORK_CHANNEL = "org.buetow.assistants/network"
        private const val NOTIFY_CHANNEL = "org.buetow.assistants/notify_gate"
        private const val NOTIFY_REQUEST = 4101

        /** The action of a notification's intent (AnswerNotifyPlugin.ACTION_OPEN). */
        private const val ACTION_OPEN = "org.buetow.assistants.OPEN_CHAT"

        /** The server's upload limit (25 MB) with a little slack. */
        private const val MAX_BYTES = 26L * 1024 * 1024
    }
}

/**
 * Hands the files of cache/share_out to the app chosen in the share
 * sheet (res/xml/share_paths.xml). A class of its own, since plugins
 * declare androidx's FileProvider for theirs.
 */
class ShareFileProvider : FileProvider()
