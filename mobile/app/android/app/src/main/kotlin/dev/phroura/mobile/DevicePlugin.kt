package dev.phroura.mobile

import android.Manifest
import android.app.ActivityManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import androidx.core.app.ActivityCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import io.flutter.embedding.engine.plugins.FlutterPlugin
import io.flutter.embedding.engine.plugins.activity.ActivityAware
import io.flutter.embedding.engine.plugins.activity.ActivityPluginBinding
import io.flutter.plugin.common.MethodChannel
import io.flutter.plugin.common.PluginRegistry

/** Only public Android settings APIs. Unknown vendor policies stay unknown. */
class DevicePlugin : FlutterPlugin, ActivityAware, PluginRegistry.RequestPermissionsResultListener {
    private lateinit var context: Context
    private lateinit var channel: MethodChannel
    private var binding: ActivityPluginBinding? = null
    private var permissionResult: MethodChannel.Result? = null
    private val permissionCode = 4702
    override fun onAttachedToEngine(binding: FlutterPlugin.FlutterPluginBinding) {
        context = binding.applicationContext
        channel = MethodChannel(binding.binaryMessenger, "dev.phroura.mobile/device")
        channel.setMethodCallHandler { call, result ->
            when (call.method) {
                "read" -> result.success(read())
                "open" -> {
                    val page = call.argument<String>("page") ?: ""
                    val activity = this.binding?.activity
                    if (page == "notifications" && Build.VERSION.SDK_INT >= 33 && activity != null &&
                        ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                        if (permissionResult != null) { result.success(null) }
                        else {
                            permissionResult = result
                            try { ActivityCompat.requestPermissions(activity, arrayOf(Manifest.permission.POST_NOTIFICATIONS), permissionCode) }
                            catch (_: Exception) { permissionResult = null; launch(listOf(notifications())); result.success(null) }
                        }
                    } else {
                        val targets = when (page) {
                            "battery" -> listOf(Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, packageUri()),
                                Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
                            "notifications", "lockScreen" -> listOf(notifications())
                            "channel" -> if (Build.VERSION.SDK_INT >= 26) listOf(Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
                                .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
                                .putExtra(Settings.EXTRA_CHANNEL_ID, call.argument<String>("channel"))) else listOf(notifications())
                            "textSize" -> listOf(Intent(Settings.ACTION_DISPLAY_SETTINGS))
                            "animations" -> listOf(Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS))
                            else -> listOf(details())
                        }
                        launch(targets)
                        result.success(null)
                    }
                }
                else -> result.notImplemented()
            }
        }
    }
    private fun read(): Map<String, Any> {
        val result = mutableMapOf<String, Any>()
        fun state(on: Boolean) = mapOf("state" to if (on) "on" else "off")
        result["notifications"] = try { state(NotificationManagerCompat.from(context).areNotificationsEnabled()) }
            catch (_: Exception) { mapOf("state" to "unknown") }
        result["battery"] = try {
            val power = context.getSystemService(Context.POWER_SERVICE) as PowerManager
            state(Build.VERSION.SDK_INT < 23 || power.isIgnoringBatteryOptimizations(context.packageName))
        } catch (_: Exception) { mapOf("state" to "unknown") }
        result["background"] = try {
            val manager = context.getSystemService(Context.ACTIVITY_SERVICE) as ActivityManager
            mapOf("state" to if (Build.VERSION.SDK_INT >= 28 && manager.isBackgroundRestricted) "off" else "unknown")
        } catch (_: Exception) { mapOf("state" to "unknown") }
        result["lockScreen"] = try {
            val show = Settings.Secure.getString(context.contentResolver, "lock_screen_show_notifications")?.toIntOrNull()
            val privateNotices = Settings.Secure.getString(context.contentResolver, "lock_screen_allow_private_notifications")?.toIntOrNull()
            when {
                show == 0 -> mapOf("state" to "off", "lockScreen" to "none")
                show == 1 && privateNotices == 0 -> mapOf("state" to "on", "lockScreen" to "hideContent")
                show == 1 && privateNotices == 1 -> mapOf("state" to "on", "lockScreen" to "all")
                else -> mapOf("state" to "unknown")
            }
        } catch (_: Exception) { mapOf("state" to "unknown") }
        result["screen"] = ScreenHistory.read(context)
        return result
    }
    private fun packageUri() = Uri.parse("package:${context.packageName}")
    private fun details() = Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, packageUri())
    private fun notifications() = if (Build.VERSION.SDK_INT >= 26) Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
        .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName) else details()
    private fun launch(targets: List<Intent>) {
        for (intent in targets + details() + Intent(Settings.ACTION_SETTINGS)) {
            try { context.startActivity(intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)); return } catch (_: Exception) {}
        }
    }
    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray): Boolean {
        if (requestCode != permissionCode) return false
        permissionResult?.success(null); permissionResult = null
        return true // Dart refreshes after this pending open completes.
    }
    override fun onAttachedToActivity(binding: ActivityPluginBinding) {
        this.binding = binding; binding.addRequestPermissionsResultListener(this)
    }
    override fun onDetachedFromActivity() {
        binding?.removeRequestPermissionsResultListener(this); binding = null
        permissionResult?.success(null); permissionResult = null
    }
    override fun onDetachedFromActivityForConfigChanges() = onDetachedFromActivity()
    override fun onReattachedToActivityForConfigChanges(binding: ActivityPluginBinding) = onAttachedToActivity(binding)
    override fun onDetachedFromEngine(binding: FlutterPlugin.FlutterPluginBinding) { channel.setMethodCallHandler(null) }
}
