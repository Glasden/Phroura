package dev.phroura.mobile

import android.content.Context
import android.content.Intent
import android.hardware.Sensor
import android.hardware.SensorEvent
import android.hardware.SensorEventListener
import android.hardware.SensorManager
import android.os.Build
import android.view.Surface
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.EventChannel

class MainActivity : FlutterActivity() {
    private val phoneService = PhoneServicePlugin()

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        phoneService.opened(intent)
    }

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        flutterEngine.plugins.add(phoneService)
        flutterEngine.plugins.add(DevicePlugin())
        flutterEngine.plugins.add(AttachmentPlugin())
        phoneService.opened(intent)
        // The glass lights its rim from where the sky is (DESIGN-mobile §9.2),
        // so it needs gravity in the screen's axes while the app is in front.
        EventChannel(flutterEngine.dartExecutor.binaryMessenger, "dev.phroura.mobile/tilt").setStreamHandler(object : EventChannel.StreamHandler {
            private var listener: SensorEventListener? = null

            override fun onListen(arguments: Any?, events: EventChannel.EventSink) {
                val sm = getSystemService(Context.SENSOR_SERVICE) as SensorManager
                val sensor = sm.getDefaultSensor(Sensor.TYPE_GRAVITY) ?: sm.getDefaultSensor(Sensor.TYPE_ACCELEROMETER)
                if (sensor == null) {
                    events.endOfStream()
                    return
                }
                val l = object : SensorEventListener {
                    override fun onSensorChanged(e: SensorEvent) {
                        val x = e.values[0].toDouble()
                        val y = e.values[1].toDouble()
                        val z = e.values[2].toDouble()
                        // The sensor's axes are the phone's; the screen's turn with it.
                        val v = when (currentDisplay()?.rotation ?: Surface.ROTATION_0) {
                            // As in Android's AccelerometerPlay sample.
                            Surface.ROTATION_90 -> doubleArrayOf(-y, x, z)
                            Surface.ROTATION_180 -> doubleArrayOf(-x, -y, z)
                            Surface.ROTATION_270 -> doubleArrayOf(y, -x, z)
                            else -> doubleArrayOf(x, y, z)
                        }
                        events.success(v)
                    }

                    override fun onAccuracyChanged(s: Sensor?, accuracy: Int) {}
                }
                sm.registerListener(l, sensor, SensorManager.SENSOR_DELAY_GAME)
                listener = l
            }

            override fun onCancel(arguments: Any?) {
                val sm = getSystemService(Context.SENSOR_SERVICE) as SensorManager
                listener?.let { sm.unregisterListener(it) }
                listener = null
            }
        })
    }

    @Suppress("DEPRECATION")
    private fun currentDisplay() = if (Build.VERSION.SDK_INT >= 30) display else windowManager.defaultDisplay
}
