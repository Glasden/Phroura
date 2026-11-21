package dev.phroura.mobile

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.ComponentName
import android.content.pm.PackageManager
import com.pravera.flutter_foreground_task.service.RebootReceiver
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import io.flutter.embedding.engine.plugins.FlutterPlugin
import io.flutter.plugin.common.MethodChannel

/** Android publicVersion is deliberately generic even when the private notice
 * includes a session name. No chat text or SSH identity crosses this channel. */
class PhoneServicePlugin : FlutterPlugin {
    private lateinit var context: Context
    private lateinit var channel: MethodChannel
    override fun onAttachedToEngine(binding: FlutterPlugin.FlutterPluginBinding) {
        context = binding.applicationContext
        channel = MethodChannel(binding.binaryMessenger, "dev.phroura.mobile/service")
        channel.setMethodCallHandler { call, result ->
            try {
                val manager = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
                when (call.method) {
                    "bootEnabled" -> {
                        // Also persists when a previously killed service is not running.
                        context.packageManager.setComponentEnabledSetting(ComponentName(context, RebootReceiver::class.java),
                            if (call.arguments == true) PackageManager.COMPONENT_ENABLED_STATE_ENABLED
                            else PackageManager.COMPONENT_ENABLED_STATE_DISABLED, PackageManager.DONT_KILL_APP)
                        result.success(null)
                    }
                    "version" -> {
                        @Suppress("DEPRECATION")
                        val info = context.packageManager.getPackageInfo(context.packageName, 0)
                        result.success(info.versionName)
                    }
                    "channels" -> {
                        val names = call.arguments as Map<*, *>
                        if (Build.VERSION.SDK_INT >= 26) {
                            for (id in listOf("needs_you", "turn_ended")) {
                                manager.createNotificationChannel(NotificationChannel(id, names[id] as String,
                                    if (id == "needs_you") NotificationManager.IMPORTANCE_HIGH else NotificationManager.IMPORTANCE_DEFAULT))
                            }
                        }
                        result.success(null)
                    }
                    "notice" -> {
                        val data = call.arguments as Map<*, *>
                        val id = (data["id"] as Number).toInt()
                        val kind = data["channel"] as String
                        val server = data["server"] as String
                        val session = data["session"] as String
                        // PendingIntent compares the URI, so include all parts of the notice identity.
                        val intent = Intent(context, MainActivity::class.java)
                            .setAction(Intent.ACTION_VIEW)
                            .setData(Uri.Builder().scheme("phroura").authority("notice")
                                .appendPath(kind).appendPath(server).appendPath(session).build())
                            .putExtra("phroura.server", server)
                            .putExtra("phroura.session", session)
                            .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
                        val tap = PendingIntent.getActivity(context, 0, intent,
                            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
                        val public = builder(kind).setContentTitle("Phroura")
                            .setContentText(data["publicBody"] as String).setVisibility(Notification.VISIBILITY_PUBLIC).build()
                        val notice = builder(kind).setContentTitle(data["title"] as String)
                            .setContentText(data["body"] as String).setContentIntent(tap)
                            .setAutoCancel(true).setCategory(Notification.CATEGORY_MESSAGE)
                            .setVisibility(Notification.VISIBILITY_PRIVATE).setPublicVersion(public)
                        (data["subText"] as? String)?.let { notice.setSubText(it) }
                        @Suppress("DEPRECATION")
                        notice.setPriority(if (kind == "needs_you") Notification.PRIORITY_HIGH else Notification.PRIORITY_DEFAULT)
                        manager.notify("$kind:$server:$session", id, notice.build())
                        result.success(null)
                    }
                    "cancelNotices" -> {
                        // Match the kind prefix across all servers, including older notices;
                        // given a server, only its own ("kind:server:session").
                        val server = call.argument<String>("server")
                        val prefixes = listOf("needs_you:", "turn_ended:").map { if (server == null) it else "$it$server:" }
                        if (Build.VERSION.SDK_INT >= 23) {
                            for (n in manager.activeNotifications) {
                                if (prefixes.any { n.tag?.startsWith(it) == true }) {
                                    manager.cancel(n.tag, n.id)
                                }
                            }
                        }
                        result.success(null)
                    }
                    "consumeOpened" -> {
                        val prefs = context.getSharedPreferences("phroura-notices", Context.MODE_PRIVATE)
                        val session = prefs.getString("opened", null)
                        val server = prefs.getString("openedServer", "") ?: ""
                        prefs.edit().remove("opened").remove("openedServer").apply()
                        result.success(session?.let { mapOf("server" to server, "session" to it) })
                    }
                    else -> result.notImplemented()
                }
            } catch (_: Exception) {
                result.error("unavailable", "Android service operation unavailable", null)
            }
        }
    }
    @Suppress("DEPRECATION")
    private fun builder(channelId: String): Notification.Builder =
        (if (Build.VERSION.SDK_INT >= 26) Notification.Builder(context, channelId) else Notification.Builder(context))
            .setSmallIcon(R.drawable.ic_stat_phroura)

    fun opened(intent: Intent?) {
        val session = intent?.getStringExtra("phroura.session") ?: return
        val server = intent.getStringExtra("phroura.server") ?: ""
        context.getSharedPreferences("phroura-notices", Context.MODE_PRIVATE).edit()
            .putString("opened", session).putString("openedServer", server).apply()
        intent.removeExtra("phroura.server")
        intent.removeExtra("phroura.session")
        channel.invokeMethod("opened", null)
    }
    override fun onDetachedFromEngine(binding: FlutterPlugin.FlutterPluginBinding) {
        channel.setMethodCallHandler(null)
    }
}
