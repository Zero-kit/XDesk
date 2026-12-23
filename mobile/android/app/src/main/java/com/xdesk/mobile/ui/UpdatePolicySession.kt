package com.xdesk.mobile.ui

import android.content.Context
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
    context: Context,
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
}
