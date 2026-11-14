package dev.phroura.mobile

import android.app.Application
import com.pravera.flutter_foreground_task.FlutterForegroundTaskLifecycleListener
import com.pravera.flutter_foreground_task.FlutterForegroundTaskPlugin
import com.pravera.flutter_foreground_task.FlutterForegroundTaskStarter
import io.flutter.embedding.engine.FlutterEngine

/** Register the small native channel in service engines too, including boot
 * when no activity (and no UI Dart isolate) has ever been created. */
class PhrouraApplication : Application(), FlutterForegroundTaskLifecycleListener {
    private var screenHistory: ScreenHistory? = null
    override fun onCreate() {
        super.onCreate()
        FlutterForegroundTaskPlugin.addTaskLifecycleListener(this)
    }
    override fun onEngineCreate(flutterEngine: FlutterEngine?) {
        flutterEngine?.plugins?.add(PhoneServicePlugin())
        try { screenHistory = ScreenHistory(this).also { it.start() } } catch (_: Exception) {}
    }
    override fun onTaskStart(starter: FlutterForegroundTaskStarter) {}
    override fun onTaskRepeatEvent() { screenHistory?.checkpoint() }
    override fun onTaskDestroy() {}
    override fun onEngineWillDestroy() { screenHistory?.stop(); screenHistory = null }
}
