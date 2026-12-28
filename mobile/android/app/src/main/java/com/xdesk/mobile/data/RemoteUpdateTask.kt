package com.xdesk.mobile.data

import androidx.core.content.edit
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.content.pm.PackageInstaller
import android.os.Build
import android.util.Log
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.contentOrNull
import java.io.File
import java.io.IOException

// PackageInstaller may restart the app immediately. Report a transition only
// after it is durable, with one retry for a transient write failure.
internal inline fun <T> persistInstallState(begin: () -> T, commit: T.() -> Boolean) {
    if (!begin().commit() && !begin().commit()) throw IOException("Could not persist installer state")
}

private fun SharedPreferences.record(change: SharedPreferences.Editor.() -> Unit) =
    // KTX edit returns Unit. Each retry needs a fresh editor and the disk result.
    persistInstallState(begin = this::edit) {
        change()
        commit()
    }

private val installDispatcher = Dispatchers.IO.limitedParallelism(1)

internal data class RemoteUpdateTask(
    val id: String, val deviceId: String, val revision: Long, val channel: UpdateChannel,
    val version: String, val buildCode: Int, val url: String, val digest: String, val status: String,
    val errorMessage: String,
) {
    fun queuedFor(targetId: String): Boolean =
        taskId.matches(id) && targetId.isNotBlank() && deviceId == targetId &&
            status == "pending" && version.isNotBlank()

    companion object {
        private val taskId = Regex("[a-f0-9]{32}")

        fun parse(json: JsonObject): RemoteUpdateTask? {
            val id = (json["id"] as? JsonPrimitive)?.contentOrNull.orEmpty()
            if (!taskId.matches(id)) return null
            val task = apiJson.decodeFromJsonElement(UpdateTaskResponse.serializer(), json)
            return RemoteUpdateTask(
                id, task.deviceId, task.revision, channelFromWire(task.channel), task.version,
                task.buildCode, task.url, task.digest, task.status, task.errorMessage,
            )
        }
    }
}

@Serializable
private data class UpdateTaskResponse(
    @SerialName("device_id") val deviceId: String,
    @SerialName("policy_rev") val revision: Long,
    val channel: String,
    @SerialName("target_version") val version: String,
    @SerialName("target_build_code") val buildCode: Int,
    @SerialName("asset_url") val url: String,
    @SerialName("asset_sha256") val digest: String,
    val status: String,
    @SerialName("error_message") val errorMessage: String = "",
)

private fun installTarget(scope: String, version: String, buildCode: Int): String = buildJsonArray {
    add(JsonPrimitive(scope))
    add(JsonPrimitive(version))
    add(JsonPrimitive(buildCode))
}.toString()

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
        val target = installTarget(scope, version, buildCode)
        val targetKey = apiJson.parseToJsonElement(target)
        return state(context).all.mapNotNull { (key, value) ->
            key.removePrefix("target:").takeIf { key.startsWith("target:") && (value == target ||
                value is String && runCatching { apiJson.parseToJsonElement(value) == targetKey }.getOrDefault(false)) }
        }
    }

    fun clearTarget(context: Context, id: String) {
        state(context).edit {
            remove("target:$id")
            remove("session:$id")
            remove("result:$id")
            remove("confirmation:$id")
        }
        if (confirmation.value?.first == id) confirmation.value = null
    }

    fun result(context: Context, id: String): Int = state(context).getInt("result:$id", Int.MIN_VALUE)
    fun awaitingUserAction(context: Context, id: String): Boolean = state(context).contains("confirmation:$id")

    suspend fun resumeConfirmation(context: Context, id: String): Boolean =
        withContext(installDispatcher) { resumeOnWorker(context.applicationContext, id) }

    private fun resumeOnWorker(context: Context, id: String): Boolean {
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
        try {
            prefs.record { remove("session:$id").remove("confirmation:$id") }
            if (session != null) installer.abandonSession(sessionId)
        } catch (error: Exception) {
            prefs.record { putInt("session:$id", sessionId).putString("confirmation:$id", saved.orEmpty()) }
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
                val target = installTarget(scope, task.version, task.buildCode)
                state(context).record { putInt("session:${task.id}", id).putString("target:${task.id}", target) }
                session.commit(result.intentSender)
            }
        } catch (failure: Exception) {
            try {
                state(context).record { remove("session:${task.id}").remove("target:${task.id}") }
            } finally {
                installer.abandonSession(id)
            }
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
            val uri = confirmationIntent?.let(::confirmationUri).orEmpty()
            prefs.record { putString("confirmation:$id", uri) }
            confirmation.value = id to confirmationIntent
            return
        }
        prefs.record {
            putInt("result:$id", status).remove("confirmation:$id")
            if (status != PackageInstaller.STATUS_SUCCESS) remove("target:$id")
        }
        if (confirmation.value?.first == id) confirmation.value = null
    }
}

class RemoteUpdateReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val app = context.applicationContext
        val pending = goAsync()
        // Process confirmation and terminal broadcasts in arrival order,
        // keeping the process alive through the final disk write.
        CoroutineScope(installDispatcher).launch {
            try {
                RemoteApkInstall.receive(app, intent)
            } catch (error: Exception) {
                Log.e("XDeskUpdatePolicy", "Installer result could not be recorded", error)
            } finally {
                pending.finish()
            }
        }
    }
}
