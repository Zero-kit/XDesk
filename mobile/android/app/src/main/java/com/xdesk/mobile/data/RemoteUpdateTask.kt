package com.xdesk.mobile.data

import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.os.Build
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

internal data class RemoteUpdateTask(
    val id: String, val deviceId: String, val revision: Long, val channel: UpdateChannel,
    val version: String, val buildCode: Int, val url: String, val digest: String, val status: String,
    val errorMessage: String,
) {
    companion object {
        fun parse(json: JSONObject): RemoteUpdateTask? {
            val id = json.optString("id")
            if (!id.matches(Regex("[a-f0-9]{32}"))) return null
            return RemoteUpdateTask(
                id, json.getString("device_id"), json.getLong("policy_rev"), channelFromWire(json.getString("channel")),
                json.getString("target_version"), json.getInt("target_build_code"), json.getString("asset_url"),
                json.getString("asset_sha256"), json.getString("status"), json.optString("error_message"),
            )
        }
    }
}

internal object RemoteApkInstall {
    val confirmation = MutableStateFlow<Pair<String, Intent?>?>(null)

    private fun state(context: Context) = context.getSharedPreferences("remote_apk_install", Context.MODE_PRIVATE)

    fun submitted(context: Context, id: String): Boolean = state(context).contains("session:$id")
    fun hasNoActiveSession(context: Context, id: String): Boolean {
        val sessionId = state(context).getInt("session:$id", -1)
        if (sessionId < 0) return true
        return runCatching {
            context.packageManager.packageInstaller.getSessionInfo(sessionId) == null
        }.getOrDefault(false)
    }

    fun runningTargets(context: Context, scope: String, version: String, buildCode: Int): List<String> {
        val target = JSONArray(listOf(scope, version, buildCode)).toString()
        return state(context).all.mapNotNull { (key, value) ->
            key.removePrefix("target:").takeIf { key.startsWith("target:") && value == target }
        }
    }

    fun clearTarget(context: Context, id: String) {
        state(context).edit().remove("target:$id").remove("session:$id").remove("result:$id")
            .remove("confirmation:$id").apply()
        if (confirmation.value?.first == id) confirmation.value = null
    }

    fun result(context: Context, id: String): Int = state(context).getInt("result:$id", Int.MIN_VALUE)
    fun awaitingUserAction(context: Context, id: String): Boolean = state(context).contains("confirmation:$id")

    fun resumeConfirmation(context: Context, id: String): Boolean {
        val prefs = state(context)
        if (!awaitingUserAction(context, id) || result(context, id) != Int.MIN_VALUE) return false
        val sessionId = prefs.getInt("session:$id", -1)
        val installer = context.packageManager.packageInstaller
        val session = installer.getSessionInfo(sessionId)
        val saved = prefs.getString("confirmation:$id", null)
        val intent = confirmation.value?.takeIf { it.first == id }?.second
            ?: saved?.takeIf { it.isNotEmpty() }
                ?.let { runCatching { Intent.parseUri(it, Intent.URI_INTENT_SCHEME) }.getOrNull() }
        if (session != null && intent != null &&
            runCatching { context.startActivity(Intent(intent).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }.isSuccess) {
            return true
        }
        // A vendor-specific intent may hold data that cannot be persisted.
        // Release the old session before preparing a fresh verified install.
        check(prefs.edit().remove("session:$id").remove("confirmation:$id").commit())
        try {
            if (session != null) installer.abandonSession(sessionId)
        } catch (error: Exception) {
            prefs.edit().putInt("session:$id", sessionId).putString("confirmation:$id", saved.orEmpty()).commit()
            throw error
        }
        if (confirmation.value?.first == id) confirmation.value = null
        return false
    }

    @Suppress("DEPRECATION")
    private fun confirmationUri(intent: Intent): String? = runCatching {
        // The standard system confirmation Intent contains a package and a session ID.
        // Compare extras so a vendor Intent with non-serializable data uses the retry path.
        val uri = intent.toUri(Intent.URI_INTENT_SCHEME)
        val restored = Intent.parseUri(uri, Intent.URI_INTENT_SCHEME)
        val extras = intent.extras
        val restoredExtras = restored.extras
        uri.takeIf {
            intent.filterEquals(restored) && intent.clipData == null && intent.flags == restored.flags &&
                extras?.keySet().orEmpty() == restoredExtras?.keySet().orEmpty() &&
                extras?.keySet().orEmpty().all { key -> extras?.get(key) == restoredExtras?.get(key) }
        }
    }.getOrNull()

    suspend fun submit(context: Context, task: RemoteUpdateTask, file: File, scope: String) = withContext(Dispatchers.IO) {
        check(!submitted(context, task.id))
        val installer = context.packageManager.packageInstaller
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
            setAppPackageName(context.packageName)
            setSize(file.length())
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_REQUIRED)
        }
        val id = installer.createSession(params)
        try {
            installer.openSession(id).use { session ->
                session.openWrite("base.apk", 0, file.length()).use { output ->
                    file.inputStream().use { it.copyTo(output) }
                    session.fsync(output)
                }
                val intent = Intent(context, RemoteUpdateReceiver::class.java).putExtra("task_id", task.id)
                val flags = PendingIntent.FLAG_UPDATE_CURRENT or if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) PendingIntent.FLAG_MUTABLE else 0
                val result = PendingIntent.getBroadcast(context, id, intent, flags)
                val target = JSONArray(listOf(scope, task.version, task.buildCode)).toString()
                check(state(context).edit().putInt("session:${task.id}", id).putString("target:${task.id}", target).commit())
                session.commit(result.intentSender)
            }
        } catch (failure: Exception) {
            state(context).edit().remove("session:${task.id}").remove("target:${task.id}").apply()
            installer.abandonSession(id)
            throw failure
        }
    }

    fun receive(context: Context, intent: Intent) {
        val id = intent.getStringExtra("task_id") ?: return
        val prefs = state(context)
        val sessionId = prefs.getInt("session:$id", -1)
        if (sessionId < 0 || intent.getIntExtra(PackageInstaller.EXTRA_SESSION_ID, -1) != sessionId) return
        val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
        if (status == PackageInstaller.STATUS_PENDING_USER_ACTION) {
            if (result(context, id) != Int.MIN_VALUE) return
            @Suppress("DEPRECATION")
            val confirmationIntent = intent.getParcelableExtra<Intent>(Intent.EXTRA_INTENT)
            prefs.edit().putString("confirmation:$id", confirmationIntent?.let(::confirmationUri).orEmpty()).commit()
            confirmation.value = id to confirmationIntent
            return
        }
        val edit = prefs.edit().putInt("result:$id", status).remove("confirmation:$id")
        if (status != PackageInstaller.STATUS_SUCCESS) edit.remove("target:$id")
        edit.commit()
        if (confirmation.value?.first == id) confirmation.value = null
    }
}

class RemoteUpdateReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        RemoteApkInstall.receive(context, intent)
    }
}
