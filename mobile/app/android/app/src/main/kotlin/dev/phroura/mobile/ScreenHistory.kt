package dev.phroura.mobile

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.Build
import android.os.PowerManager
import org.json.JSONArray
import org.json.JSONObject

/** Service-engine lifetime only. Records transitions, never a per-second write. */
class ScreenHistory(private val context: Context) {
    companion object {
        private const val store = "phroura-keepalive"
        private const val key = "screen.v1"
        fun read(context: Context): Map<String, Any> {
            return try {
                val j = JSONObject(context.getSharedPreferences(store, Context.MODE_PRIVATE).getString(key, "{}") ?: "{}")
                val events = j.optJSONArray("events") ?: JSONArray()
                mapOf("since" to j.optLong("since", System.currentTimeMillis()), "events" to
                    (0 until events.length()).map { i -> val e = events.getJSONObject(i)
                        mapOf("at" to e.getLong("at"), "kind" to e.getString("kind")) })
            } catch (_: Exception) { mapOf("events" to emptyList<Map<String, Any>>()) }
        }
    }
    private val receiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            if (intent?.action == Intent.ACTION_SCREEN_OFF) record("off")
            if (intent?.action == Intent.ACTION_SCREEN_ON) record("on")
        }
    }
    private var registered = false
    fun start() {
        if (registered) return
        val filter = IntentFilter().apply { addAction(Intent.ACTION_SCREEN_OFF); addAction(Intent.ACTION_SCREEN_ON) }
        if (Build.VERSION.SDK_INT >= 33) context.registerReceiver(receiver, filter, Context.RECEIVER_NOT_EXPORTED)
        else context.registerReceiver(receiver, filter)
        registered = true
        // If the previous engine died, only the last checkpoint is observed.
        val prefs = context.getSharedPreferences(store, Context.MODE_PRIVATE)
        val old = try { JSONObject(prefs.getString(key, "{}") ?: "{}") } catch (_: Exception) { JSONObject() }
        if (old.optBoolean("active")) record("on", old.optLong("observedAt", System.currentTimeMillis()))
        record("on")
        val power = context.getSystemService(Context.POWER_SERVICE) as PowerManager
        if (!power.isInteractive) record("off")
    }
    fun stop() {
        if (!registered) return
        context.unregisterReceiver(receiver); registered = false; record("on")
    }
    fun checkpoint() {
        val prefs = context.getSharedPreferences(store, Context.MODE_PRIVATE)
        val j = try { JSONObject(prefs.getString(key, "{}") ?: "{}") } catch (_: Exception) { JSONObject() }
        val events = j.optJSONArray("events") ?: JSONArray()
        val kind = if (events.length() > 0) events.getJSONObject(events.length() - 1).optString("kind", "on") else "on"
        record(kind) // Also trim quiet histories once a minute.
    }
    private fun record(kind: String, at: Long = System.currentTimeMillis()) {
        val now = System.currentTimeMillis()
        val prefs = context.getSharedPreferences(store, Context.MODE_PRIVATE)
        val j = try { JSONObject(prefs.getString(key, "{}") ?: "{}") } catch (_: Exception) { JSONObject() }
        val old = j.optJSONArray("events") ?: JSONArray()
        val cutoff = now - 24L * 60 * 60 * 1000
        val kept = JSONArray()
        var baseline: String? = null
        for (i in 0 until old.length()) {
            val event = old.optJSONObject(i) ?: continue
            if (event.optLong("at") < cutoff) baseline = event.optString("kind") else kept.put(event)
        }
        val next = JSONArray()
        if (baseline != null) next.put(JSONObject().put("at", cutoff).put("kind", baseline))
        for (i in 0 until kept.length()) next.put(kept.get(i))
        if (next.length() == 0 || next.getJSONObject(next.length() - 1).optString("kind") != kind) {
            next.put(JSONObject().put("at", at.coerceAtLeast(cutoff)).put("kind", kind))
        }
        prefs.edit().putString(key, JSONObject().put("since", j.optLong("since", now)).put("events", next).put("active", registered).put("observedAt", now).toString()).apply()
    }
}
