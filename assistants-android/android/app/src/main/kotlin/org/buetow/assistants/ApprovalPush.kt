package org.buetow.assistants

import android.Manifest
import android.app.Activity
import android.app.AlertDialog
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import org.unifiedpush.android.connector.FailedReason
import org.unifiedpush.android.connector.PushService
import org.unifiedpush.android.connector.UnifiedPush
import org.unifiedpush.android.connector.data.PushEndpoint
import org.unifiedpush.android.connector.data.PushMessage
import java.util.UUID

/** The distributor can bind here without starting Flutter or opening the app. */
class ApprovalPush : PushService() {
    override fun onNewEndpoint(endpoint: PushEndpoint, instance: String) {
        if (!isCurrent(instance) || endpoint.temporary) return
        val keys = endpoint.pubKeySet ?: return failed(instance)
        settings(this).edit()
            .putString("endpoint", endpoint.url)
            .putString("p256dh", keys.pubKey)
            .putString("auth", keys.auth)
            .remove("error").apply()
        changed?.invoke()
    }

    override fun onRegistrationFailed(reason: FailedReason, instance: String) = failed(instance)
    override fun onUnregistered(instance: String) = failed(instance)

    private fun failed(instance: String) {
        if (!isCurrent(instance)) return
        settings(this).edit().remove("endpoint").remove("p256dh").remove("auth")
            .putString("error", "The push distributor could not register this device. Check its settings and try again.")
            .apply()
        changed?.invoke()
    }

    override fun onMessage(message: PushMessage, instance: String) {
        if (!isCurrent(instance) || !message.decrypted || visible) return
        val expires = message.content.decodeToString().toLongOrNull() ?: return
        val seconds = expires - System.currentTimeMillis() / 1000
        if (seconds !in 1..120) return
        if (Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) return
        show(seconds)
    }

    private fun isCurrent(instance: String): Boolean =
        settings(this).getString("instance", null) == instance

    private fun show(seconds: Long) {
        val manager = getSystemService(NotificationManager::class.java)
        if (Build.VERSION.SDK_INT >= 26) {
            manager.createNotificationChannel(NotificationChannel(CHANNEL_ID, "Browser approvals",
                NotificationManager.IMPORTANCE_HIGH))
        }
        val intent = Intent(this, MainActivity::class.java).setAction(ACTION)
            .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        val tap = PendingIntent.getActivity(this, ID, intent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val note = NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.ic_dialog_info)
            .setContentTitle("Browser approval needed")
            .setVisibility(Notification.VISIBILITY_SECRET)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setTimeoutAfter(seconds * 1000)
            .setAutoCancel(true)
            .setContentIntent(tap)
            .build()
        manager.notify(ID, note)
    }

    companion object {
        const val ACTION = "org.buetow.assistants.BROWSER_APPROVAL"
        const val CHANNEL = "org.buetow.assistants/approval_push"
        private const val CHANNEL_ID = "browser_approvals"
        private const val ID = 51892
        var changed: (() -> Unit)? = null
        var visible = false

        private fun settings(context: Context) =
            context.getSharedPreferences("approval_push", Context.MODE_PRIVATE)

        fun clearNote(context: Context) = context.getSystemService(NotificationManager::class.java).cancel(ID)

        fun handle(activity: Activity, call: MethodCall, result: MethodChannel.Result) {
            when (call.method) {
                "state" -> result.success(settings(activity).all)
                "enable" -> choose(activity, call, result)
                "disable" -> {
                    disable(activity)
                    result.success(null)
                }
                else -> result.notImplemented()
            }
        }

        private fun disable(context: Context) {
            val prefs = settings(context)
            val instance = prefs.getString("instance", null)
            prefs.edit().clear().commit()
            if (instance != null) UnifiedPush.unregister(context, instance)
            clearNote(context)
        }

        private fun choose(activity: Activity, call: MethodCall, result: MethodChannel.Result) {
            val scope = call.argument<String>("scope")
            val vapid = call.argument<String>("vapid")
            if (scope == null || vapid == null) {
                result.error("configuration", "Could not read the server's push configuration.", null)
                return
            }
            val distributors = UnifiedPush.getDistributors(activity)
            if (distributors.isEmpty()) {
                result.error("no_distributor", "Install and configure a UnifiedPush distributor such as ntfy first.", null)
                return
            }
            fun select(distributor: String) {
                // Keep the device ID when reconnecting to the same server so
                // the new endpoint replaces the one already on that server.
                val prefs = settings(activity)
                val old = prefs.getString("instance", null)
                val sameServer = prefs.getString("scope", null) == scope
                val id = (if (sameServer) prefs.getString("id", null) else null) ?: UUID.randomUUID().toString()
                val instance = UUID.randomUUID().toString()
                prefs.edit().clear().putString("scope", scope).putString("id", id)
                    .putString("instance", instance).apply()
                try {
                    if (old != null) UnifiedPush.unregister(activity, old)
                    UnifiedPush.saveDistributor(activity, distributor)
                    UnifiedPush.register(activity, instance, "Assistants browser approvals", vapid)
                    result.success(true)
                } catch (_: IllegalArgumentException) {
                    result.error("registration", "The distributor could not register browser alerts.", null)
                }
            }
            val labels = distributors.map { activity.packageManager.getApplicationLabel(
                activity.packageManager.getApplicationInfo(it, 0)) }.toTypedArray()
            AlertDialog.Builder(activity).setTitle("Push distributor")
                .setItems(labels) { _, at -> select(distributors[at]) }
                .setNegativeButton("Cancel") { _, _ -> result.success(false) }
                .setOnCancelListener { result.success(false) }.show()
        }
    }
}
