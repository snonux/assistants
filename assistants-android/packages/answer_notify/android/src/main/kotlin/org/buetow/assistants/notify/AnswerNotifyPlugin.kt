package org.buetow.assistants.notify

import android.app.ActivityManager
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import io.flutter.embedding.engine.plugins.FlutterPlugin
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel

/**
 * The app's notifications ("Coach: 2 new answers"), over the platform's
 * NotificationManager and nothing else.
 *
 * A plugin, because the background job (WorkManager) runs the Dart code
 * in an engine without an activity, where only plugins are registered:
 * MainActivity's channels do not exist there. It needs a Context only.
 *
 * - "show": {tag, title, text, publicTitle, bot, chat, silent}. One
 *   notification per tag (a bot's id), replaced when shown again. On
 *   the lock screen only publicTitle appears (visibility private). A tap
 *   starts the app's launcher activity with the action [ACTION_OPEN]
 *   and the extras "bot" and "chat", and removes the notification.
 * - "cancel": {tag}; "cancelAll".
 * - "allowed": notifications are permitted and not switched off.
 * - "foreground": the app is on screen.
 */
class AnswerNotifyPlugin : FlutterPlugin, MethodChannel.MethodCallHandler {
    private var channel: MethodChannel? = null
    private lateinit var context: Context

    override fun onAttachedToEngine(binding: FlutterPlugin.FlutterPluginBinding) {
        context = binding.applicationContext
        channel = MethodChannel(binding.binaryMessenger, CHANNEL).also { it.setMethodCallHandler(this) }
    }

    override fun onDetachedFromEngine(binding: FlutterPlugin.FlutterPluginBinding) {
        channel?.setMethodCallHandler(null)
        channel = null
    }

    private val manager: NotificationManager
        get() = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager

    override fun onMethodCall(call: MethodCall, result: MethodChannel.Result) {
        try {
            when (call.method) {
                "show" -> {
                    show(call)
                    result.success(null)
                }
                "cancel" -> {
                    manager.cancel(call.argument<String>("tag"), ID)
                    result.success(null)
                }
                "cancelAll" -> {
                    manager.cancelAll()
                    result.success(null)
                }
                "allowed" -> result.success(allowed())
                "foreground" -> result.success(foreground())
                else -> result.notImplemented()
            }
        } catch (e: Exception) {
            result.error("notify_failed", e.message, null)
        }
    }

    private fun allowed(): Boolean = Build.VERSION.SDK_INT < 24 || manager.areNotificationsEnabled()

    /** The process has something on screen (an activity in front). */
    private fun foreground(): Boolean {
        val state = ActivityManager.RunningAppProcessInfo()
        ActivityManager.getMyMemoryState(state)
        return state.importance == ActivityManager.RunningAppProcessInfo.IMPORTANCE_FOREGROUND
    }

    /** The channel a person sees in the system's settings; made once. */
    private fun ensureChannel() {
        if (Build.VERSION.SDK_INT < 26) return
        val channel = NotificationChannel(CHANNEL_ID, "New answers", NotificationManager.IMPORTANCE_DEFAULT)
        channel.description = "Answers that arrived while the app was closed"
        // The text of an answer stays off the lock screen.
        channel.lockscreenVisibility = Notification.VISIBILITY_PRIVATE
        manager.createNotificationChannel(channel)
    }

    @Suppress("DEPRECATION")
    private fun builder(): Notification.Builder =
        if (Build.VERSION.SDK_INT >= 26) Notification.Builder(context, CHANNEL_ID) else Notification.Builder(context)

    /**
     * Starts the app with the bot and chat as extras. The data address
     * makes the intents of two bots different ones (extras alone do
     * not), so each notification keeps its own target.
     */
    private fun tapIntent(tag: String, bot: String, chat: String): PendingIntent? {
        val launch = context.packageManager.getLaunchIntentForPackage(context.packageName) ?: return null
        launch.action = ACTION_OPEN
        launch.data = Uri.parse("assistants://open/" + Uri.encode(bot) + "/" + Uri.encode(chat))
        launch.putExtra("bot", bot).putExtra("chat", chat)
        launch.flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP
        val flags = PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        return PendingIntent.getActivity(context, tag.hashCode(), launch, flags)
    }

    private fun show(call: MethodCall) {
        val tag = call.argument<String>("tag") ?: return
        val title = call.argument<String>("title") ?: ""
        val text = call.argument<String>("text") ?: ""
        val publicTitle = call.argument<String>("publicTitle") ?: ""
        ensureChannel()
        // What the lock screen shows instead: no bot, no words of an answer.
        val public = builder().setSmallIcon(R.drawable.ic_stat_answer).setContentTitle(publicTitle).build()
        val note = builder()
            .setSmallIcon(R.drawable.ic_stat_answer)
            .setContentTitle(title)
            .setAutoCancel(true)
            .setOnlyAlertOnce(call.argument<Boolean>("silent") ?: false)
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setPublicVersion(public)
            .setCategory(Notification.CATEGORY_MESSAGE)
            .setContentIntent(tapIntent(tag, call.argument<String>("bot") ?: "", call.argument<String>("chat") ?: ""))
        if (text.isNotEmpty()) {
            note.setContentText(text).setStyle(Notification.BigTextStyle().bigText(text))
        }
        manager.notify(tag, ID, note.build())
    }

    companion object {
        private const val CHANNEL = "org.buetow.assistants/notify"
        private const val CHANNEL_ID = "answers"

        /** Every notification has this id; its tag tells them apart. */
        private const val ID = 1

        /** The action of the intent a tap sends to the launcher activity. */
        const val ACTION_OPEN = "org.buetow.assistants.OPEN_CHAT"
    }
}
