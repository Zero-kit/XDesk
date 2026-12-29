package com.xdesk.mobile.ui

import androidx.core.content.edit
import androidx.core.net.toUri
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.os.SystemClock
import android.provider.Settings
import android.util.Log
import androidx.compose.runtime.*
import com.xdesk.mobile.BuildConfig
import com.xdesk.mobile.R
import com.xdesk.mobile.data.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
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
    private fun scopeKey(accountId: String) = storedJsonKey(session.serverUrl, accountId, deviceId)
    private val mutex = Mutex()
    private val updater = AppUpdater(context.applicationContext)
    private var missingInstallerSession: Pair<String, Long>? = null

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
                prefs.edit { putString(credentialKey, it) }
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
        if (task != null && task.deviceId == deviceId) {
            if (task.status == "pending" && task.revision == policy.revision &&
                policy.reportedRevision == policy.revision && policy.reportedChannel == actual.wireName() &&
                task.channel == policy.effective && task.channel != actual) {
                api.reportRemoteUpdateTask(session, task, "failed", "update_task_channel_mismatch").onSuccess {
                    remoteTask = task.copy(status = "failed", errorMessage = "update_task_channel_mismatch")
                }
            } else {
                finishRemoteTask(task)
            }
        }
        for (id in RemoteApkInstall.runningTargets(context, key, BuildConfig.VERSION_NAME, BuildConfig.VERSION_CODE)) {
            if (id != task?.id || task.status in setOf("canceled", "timed_out", "succeeded")) reportInstalledTask(id)
        }
    }

    private suspend fun finishRemoteTask(task: RemoteUpdateTask) {
        val result = RemoteApkInstall.result(context, task.id)
        val runningTarget = BuildConfig.VERSION_NAME == task.version && BuildConfig.VERSION_CODE == task.buildCode
        val missing = task.status == "awaiting_confirmation" && result == Int.MIN_VALUE &&
            !runningTarget && RemoteApkInstall.hasNoActiveSession(context, task.id)
        val now = SystemClock.elapsedRealtime()
        missingInstallerSession = if (missing) {
            missingInstallerSession?.takeIf { it.first == task.id } ?: (task.id to now)
        } else null
        if (task.status == "awaiting_confirmation") {
            when {
                runningTarget ->
                    reportInstalledTask(task.id)
                result == PackageInstaller.STATUS_SUCCESS ->
                    api.reportRemoteUpdateTask(session, task, "installing")
                result == PackageInstaller.STATUS_FAILURE_ABORTED -> api.reportRemoteUpdateTask(session, task, "canceled")
                result > PackageInstaller.STATUS_SUCCESS -> api.reportRemoteUpdateTask(session, task, "failed")
                // Allow time for a result after the session disappears or setup is interrupted.
                missingInstallerSession?.let { now - it.second >= 5_000 } == true ->
                    api.reportRemoteUpdateTask(session, task, "canceled").onSuccess {
                        RemoteApkInstall.clearTarget(context, task.id)
                    }
            }
        } else if (task.status == "installing" && runningTarget) {
            reportInstalledTask(task.id)
        } else if (task.status in setOf("canceled", "timed_out") && runningTarget &&
            RemoteApkInstall.submitted(context, task.id)) {
            reportInstalledTask(task.id)
        }
    }

    private suspend fun reportInstalledTask(id: String) {
        val result = api.reportRemoteUpdateTask(session, id, "succeeded")
        if (result.isSuccess || (result.exceptionOrNull() as? UpdatePolicyHttpException)?.status == 409) {
            RemoteApkInstall.clearTarget(context, id)
        }
    }

    suspend fun prepareRemoteTask(task: RemoteUpdateTask): Result<Unit> = mutex.withLock {
        runCatching {
            val policy = checkNotNull(local)
            check(task.deviceId == deviceId && task.revision == policy.revision && task.channel == channel)
            if (RemoteApkInstall.resumeConfirmation(context, task.id)) return@runCatching
            if (RemoteApkInstall.submitted(context, task.id)) return@runCatching
            if (!context.packageManager.canRequestPackageInstalls()) {
                context.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, "package:${context.packageName}".toUri())
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                return@runCatching
            }
            val versionOrder = requireNotNull(compareSemver(BuildConfig.VERSION_NAME, task.version))
            if (versionOrder >= 0 && BuildConfig.VERSION_CODE >= task.buildCode && task.status == "pending") {
                api.reportRemoteUpdateTask(session, task, "satisfied").getOrThrow()
                return@runCatching
            }
            val update = updater.checkForUpdates(channel).getOrThrow()
            try {
                check(versionOrder <= 0 && BuildConfig.VERSION_CODE < task.buildCode)
                check(update.hasUpdate && update.latestVersion == task.version &&
                    update.latestBuildCode == task.buildCode && update.downloadUrl == task.url &&
                    update.apkDigest == "sha256:${task.digest}")
                if (task.status == "pending") api.reportRemoteUpdateTask(session, task, "downloading").getOrThrow()
                val file = updater.prepareApk(context, update, channel) { _, _, _ -> }.getOrThrow()
                if (task.status == "pending" || task.status == "downloading") {
                    api.reportRemoteUpdateTask(session, task, "verifying").getOrThrow()
                }
                if (task.status != "awaiting_confirmation") {
                    api.reportRemoteUpdateTask(session, task, "awaiting_confirmation").getOrThrow()
                }
                RemoteApkInstall.submit(context, task, file, scopeKey(checkNotNull(snapshot).accountId))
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
        prefs.edit {
            putString("epoch:$key", policy.epoch)
            putLong("revision:$key", policy.revision)
            putString("channel:$key", next.wireName())
            putBoolean("preview", next == UpdateChannel.Preview)
        }
        if (channel != next) automaticCheck = null
        channel = next
    }

    suspend fun saveDefault(next: UpdateChannel): Result<UpdatePolicies> =
        api.saveDefaultUpdateChannel(session, next).onSuccess { refresh() }

    suspend fun saveOverride(id: String, value: String, locked: Boolean): Result<UpdatePolicies> =
        api.saveDeviceUpdatePolicy(session, id, value, locked).onSuccess { refresh() }

    suspend fun deviceUpdateTask(id: String) = api.deviceUpdateTask(session, id)

    suspend fun fetchDevicePolicy(id: String) = api.fetchUpdatePolicies(session)
        .map { policies -> policies.devices.firstOrNull { it.id == id } }

    suspend fun scheduleDeviceUpdate(id: String) = api.scheduleDeviceUpdate(session, id).onSuccess { refresh() }

    suspend fun cancelDeviceUpdate(id: String, task: RemoteUpdateTask, endWaiting: Boolean = false) =
        api.cancelDeviceUpdate(session, id, task, endWaiting).onSuccess { refresh() }
}
