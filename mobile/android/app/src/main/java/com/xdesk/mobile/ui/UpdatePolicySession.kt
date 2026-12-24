package com.xdesk.mobile.ui

import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.net.Uri
import android.os.Build
import android.provider.Settings
import android.util.Log
import androidx.compose.runtime.*
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.R
import com.xdesk.mobile.data.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import org.json.JSONArray
import java.util.UUID

private const val UPDATE_POLICY_LOG = "XDeskUpdatePolicy"

internal val LocalUpdatePolicySession = staticCompositionLocalOf<UpdatePolicySession?> { null }

internal class UpdatePolicySession(
    private val context: Context,
    private val session: AuthSession,
    private val api: XDeskApi,
    private val deviceId: String,
) {
    private val prefs = context.getSharedPreferences("app_updates", Context.MODE_PRIVATE)
    private fun scopeKey(accountId: String) = JSONArray(listOf(session.serverUrl, accountId, deviceId)).toString()
    private val mutex = Mutex()
    private val updater = AppUpdater(context.applicationContext)

    var snapshot by mutableStateOf<UpdatePolicies?>(null)
        private set
    var loadError by mutableStateOf<Int?>(null)
        private set
    var channel by mutableStateOf(getUpdateChannel(context))
        private set

    var automaticCheck by mutableStateOf<Result<AppUpdateInfo>?>(null)
        private set
    var remoteTask by mutableStateOf<RemoteUpdateTask?>(null)
        private set

    suspend fun checkCurrentChannel() {
        val selected = channel
        val result = updater.checkForUpdates(selected)
        if (channel == selected) automaticCheck = result
    }

    val local: DeviceUpdatePolicy?
        get() = snapshot?.devices?.firstOrNull { it.id == deviceId && snapshot?.localDeviceId == deviceId }

    suspend fun refresh() = mutex.withLock {
        var policies = api.fetchUpdatePolicies(session)
            .onFailure {
                Log.w(UPDATE_POLICY_LOG, "Fetch policy failed (${it.javaClass.simpleName})")
                loadError = when ((it as? UpdatePolicyHttpException)?.status) {
                    404, 405, 501 -> R.string.update_policy_unsupported
                    401, 403 -> R.string.update_policy_access_denied
                    else -> R.string.update_policy_load_failed
                }
            }
            .getOrNull() ?: return@withLock
        loadError = null
        val key = scopeKey(policies.accountId)
        if (policies.localDeviceId.isEmpty() && policies.devices.any { it.id == deviceId }) {
            val credentialKey = "device_credential:$key"
            val credential = prefs.getString(credentialKey, null) ?: UUID.randomUUID().toString().also {
                prefs.edit().putString(credentialKey, it).apply()
            }
            policies = api.bindUpdateDevice(session, deviceId, credential)
                .onFailure { Log.w(UPDATE_POLICY_LOG, "Bind device failed (${it.javaClass.simpleName})") }
                .getOrNull() ?: policies
        }
        snapshot = policies
        val policy = local ?: return@withLock
        val revision = if (prefs.getString("epoch:$key", null) == policy.epoch) prefs.getLong("revision:$key", -1) else -1
        if (policy.revision < revision) return@withLock
        val actual = if (policy.revision > revision) policy.effective
            else channelFromWire(prefs.getString("channel:$key", "stable").orEmpty())
        rememberChannel(key, actual, policy)
        if (policy.reportedRevision != policy.revision || policy.reportedChannel != actual.wireName() ||
            policy.reportedVersion != BuildConfig.VERSION_NAME || policy.reportedBuildCode != BuildConfig.VERSION_CODE) {
            reportChannel(actual, policy.revision)
        }
        val task = api.fetchRemoteUpdateTask(session).getOrNull()
        remoteTask = task
        if (task != null && task.deviceId == deviceId) finishRemoteTask(task)
    }

    private suspend fun finishRemoteTask(task: RemoteUpdateTask) {
        val result = RemoteApkInstall.result(context, task.id)
        val runningTarget = BuildConfig.VERSION_NAME == task.version && BuildConfig.VERSION_CODE == task.buildCode
        if (task.status == "awaiting_confirmation") {
            when {
                result == PackageInstaller.STATUS_SUCCESS || RemoteApkInstall.submitted(context, task.id) && runningTarget ->
                    api.reportRemoteUpdateTask(session, task, "installing").onSuccess {
                        if (runningTarget) api.reportRemoteUpdateTask(session, task, "succeeded")
                    }
                result == PackageInstaller.STATUS_FAILURE_ABORTED -> api.reportRemoteUpdateTask(session, task, "canceled")
                result > PackageInstaller.STATUS_SUCCESS -> api.reportRemoteUpdateTask(session, task, "failed")
            }
        } else if (task.status == "installing" && runningTarget && RemoteApkInstall.submitted(context, task.id)) {
            api.reportRemoteUpdateTask(session, task, "succeeded")
        }
    }

    suspend fun prepareRemoteTask(task: RemoteUpdateTask): Result<Unit> = mutex.withLock {
        runCatching {
            val policy = checkNotNull(local)
            check(task.deviceId == deviceId && task.revision == policy.revision && task.channel == channel)
            if (RemoteApkInstall.resumeConfirmation(context, task.id)) return@runCatching
            if (RemoteApkInstall.submitted(context, task.id)) return@runCatching
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && !context.packageManager.canRequestPackageInstalls()) {
                context.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${context.packageName}"))
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                return@runCatching
            }
            val versionOrder = compareSemver(BuildConfig.VERSION_NAME, task.version)
            if (versionOrder >= 0 && BuildConfig.VERSION_CODE >= task.buildCode && task.status == "pending") {
                api.reportRemoteUpdateTask(session, task, "satisfied").getOrThrow()
                return@runCatching
            }
            check(versionOrder <= 0 && BuildConfig.VERSION_CODE < task.buildCode)
            val update = updater.checkForUpdates(channel).getOrThrow()
            check(update.hasUpdate && update.latestVersion == task.version && update.downloadUrl == task.url &&
                update.apkDigest == "sha256:${task.digest}")
            if (task.status == "pending") api.reportRemoteUpdateTask(session, task, "downloading").getOrThrow()
            try {
                val file = updater.prepareApk(context, update, channel) { _, _, _ -> }.getOrThrow()
                if (task.status == "pending" || task.status == "downloading") {
                    api.reportRemoteUpdateTask(session, task, "verifying").getOrThrow()
                }
                if (task.status != "awaiting_confirmation") {
                    api.reportRemoteUpdateTask(session, task, "awaiting_confirmation").getOrThrow()
                }
                RemoteApkInstall.submit(context, task, file)
            } catch (error: Exception) {
                if (error is kotlinx.coroutines.CancellationException) throw error
                api.reportRemoteUpdateTask(session, task, "failed")
                throw error
            }
            Unit
        }
    }

    suspend fun selectLocal(next: UpdateChannel) = mutex.withLock {
        val policy = local ?: return@withLock
        val key = scopeKey(snapshot?.accountId ?: return@withLock)
        if (policy.locked || prefs.getString("epoch:$key", null) != policy.epoch || prefs.getLong("revision:$key", -1) != policy.revision) return@withLock
        rememberChannel(key, next, policy)
        reportChannel(next, policy.revision)
    }

    private suspend fun reportChannel(channel: UpdateChannel, revision: Long) {
        api.reportUpdatePolicy(session, channel, revision)
            .onFailure { Log.w(UPDATE_POLICY_LOG, "Report channel failed (${it.javaClass.simpleName})") }
    }

    private fun rememberChannel(key: String, next: UpdateChannel, policy: DeviceUpdatePolicy) {
        prefs.edit().putString("epoch:$key", policy.epoch).putLong("revision:$key", policy.revision).putString("channel:$key", next.wireName())
            .putBoolean("preview", next == UpdateChannel.Preview).apply()
        if (channel != next) automaticCheck = null
        channel = next
    }

    suspend fun saveDefault(next: UpdateChannel): Result<UpdatePolicies> =
        api.saveDefaultUpdateChannel(session, next).onSuccess { refresh() }

    suspend fun saveOverride(id: String, value: String, locked: Boolean): Result<UpdatePolicies> =
        api.saveDeviceUpdatePolicy(session, id, value, locked).onSuccess { refresh() }

    suspend fun deviceUpdateTask(id: String) = api.deviceUpdateTask(session, id)

    suspend fun scheduleDeviceUpdate(id: String) = api.scheduleDeviceUpdate(session, id)

    suspend fun cancelDeviceUpdate(id: String, task: RemoteUpdateTask) = api.cancelDeviceUpdate(session, id, task)
}
