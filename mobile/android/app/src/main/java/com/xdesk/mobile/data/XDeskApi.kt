package com.xdesk.mobile.data

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.os.Build
import com.xdesk.mobile.BuildConfig
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import okhttp3.Call
import okhttp3.Callback
import java.io.IOException
import java.net.SocketTimeoutException
import kotlin.coroutines.resume
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject
import java.util.concurrent.TimeUnit

internal class UpdatePolicyHttpException(val status: Int) : IllegalStateException(msgText(R.string.operation_failed))
internal class AccountSessionExpired : SecurityException(msgText(R.string.account_sync_session_expired))
internal class MobileDeviceOwnershipConflict : IllegalStateException("device_owned_by_another_account")

internal fun normalizeServerUrl(raw: String): String? {
    val value = raw.trim()
    if (value.isEmpty() || value.any { it.isWhitespace() || it == '\\' }) return null
    val base = if ("://" in value) value else "https://$value"
    val authority = base.substringAfter("://").substringBefore('/')
    if (authority.isEmpty() || '@' in authority) return null
    val url = base.toHttpUrlOrNull() ?: return null
    if (url.query != null || url.fragment != null) return null
    return url.toString().trimEnd('/')
}

// Classify only literal LAN addresses and mDNS names. Never do DNS on the
// main thread or gate a public server on optional peer-to-peer permission.
internal fun isLanServer(server: String): Boolean {
    val host = server.toHttpUrlOrNull()?.host?.trimEnd('.') ?: return false
    if (host.endsWith(".local")) return true
    if (':' in host) {
        val prefix = host.substringBefore(':').toIntOrNull(16) ?: return false
        return prefix in 0xfc00..0xfdff || prefix in 0xfe80..0xfebf
    }
    val ip = host.split('.')
    if (ip.size != 4) return false
    val (first, second) = ip.map { part -> part.toIntOrNull()?.takeIf { it in 0..255 } ?: return false }
    return first == 10 || first == 172 && second in 16..31 ||
        first == 192 && second == 168 || first == 169 && second == 254
}

internal fun verifiedHealth(
    status: Any?,
    version: Any?,
    initialized: Any?,
    registrationOpen: Any?,
    rttMs: Long,
): HealthInfo {
    require(status == "ok" && version is String && version.isNotBlank() &&
        initialized is Boolean && registrationOpen is Boolean) { "Invalid XDesk health response" }
    return HealthInfo("ok", version, rttMs, registrationOpen)
}

class XDeskApi(
    private val insecureTlsServer: () -> String = { "" },
) {
    private val jsonMedia = "application/json; charset=utf-8".toMediaType()
    private val previewSlots = Semaphore(3)
    private val baseClient = OkHttpClient.Builder()
        // The API and its WebSockets use only the configured origin. Never
        // forward credentials or a signaling ticket to a redirect target.
        .followRedirects(false)
        .addInterceptor { chain ->
            chain.proceed(chain.request().newBuilder()
                .header("Accept-Language", com.xdesk.mobile.messageLocale().toLanguageTag())
                .build())
        }
        .connectTimeout(6, TimeUnit.SECONDS)
        .readTimeout(10, TimeUnit.SECONDS)
        .build()

    private val tlsLock = Any()
    private var cachedInsecureUrl: String = ""
    private var cachedInsecureClient: OkHttpClient? = null

    private fun clientFor(url: HttpUrl, overrideInsecureUrl: String = ""): OkHttpClient {
        if (overrideInsecureUrl.isNotEmpty()) {
            return if (insecureTlsMatchesUrl(overrideInsecureUrl, url)) {
                buildInsecureOkHttpClient(baseClient, overrideInsecureUrl)
            } else {
                baseClient
            }
        }
        val activeInsecureUrl = insecureTlsServer()
        val insecure = synchronized(tlsLock) {
            if (activeInsecureUrl != cachedInsecureUrl) {
                cachedInsecureClient?.connectionPool?.evictAll()
                cachedInsecureUrl = activeInsecureUrl
                cachedInsecureClient = activeInsecureUrl.takeIf { it.startsWith("https://") }
                    ?.let { buildInsecureOkHttpClient(baseClient, it) }
            }
            cachedInsecureClient
        }
        return if (insecure != null && insecureTlsMatchesUrl(activeInsecureUrl, url)) insecure else baseClient
    }

    private fun clientFor(rawUrl: String): OkHttpClient {
        val httpUrl = rawUrl.replaceFirst("wss://", "https://").replaceFirst("ws://", "http://").toHttpUrlOrNull()
        return if (httpUrl != null) clientFor(httpUrl) else baseClient
    }

    private fun normalizeUrl(raw: String): String =
        requireNotNull(normalizeServerUrl(raw)) { msgText(R.string.server_address_invalid) }

    suspend fun fetchHealth(serverUrl: String, allowInsecureDraft: Boolean = false): Result<HealthInfo> {
        val request = runCatching {
            Request.Builder().url("${normalizeUrl(serverUrl)}/api/health").build()
        }.getOrElse { return Result.failure(it) }
        val overrideInsecure = request.url.takeIf { allowInsecureDraft && it.isHttps }
            ?.let { normalizeServerUrl(serverUrl).orEmpty() }.orEmpty()
        val activeClient = clientFor(request.url, overrideInsecure)
        val start = android.os.SystemClock.elapsedRealtime()
        return withTimeoutOrNull(5_000L) {
            suspendCancellableCoroutine<Result<HealthInfo>> { pending ->
                val call = activeClient.newCall(request)
                pending.invokeOnCancellation { call.cancel() }
                call.enqueue(object : Callback {
                    override fun onFailure(call: Call, e: IOException) = pending.resume(Result.failure(e))

                    override fun onResponse(call: Call, response: Response) {
                        pending.resume(runCatching {
                            response.use {
                                check(it.isSuccessful) { "health http ${it.code}" }
                                val obj = JSONObject(it.body.string())
                                verifiedHealth(
                                    obj.opt("status"), obj.opt("version"),
                                    obj.opt("initialized"), obj.opt("registration_open"),
                                    android.os.SystemClock.elapsedRealtime() - start,
                                )
                            }
                        })
                    }
                })
            }
        } ?: Result.failure(SocketTimeoutException("XDesk health check timed out"))
    }

    suspend fun login(serverUrl: String, username: String, password: String): Result<AuthSession> =
        authenticate(serverUrl, "/api/auth/login", username, password)

    suspend fun register(serverUrl: String, username: String, password: String): Result<AuthSession> =
        authenticate(serverUrl, "/api/auth/register", username, password)

    private suspend fun authenticate(
        serverUrl: String,
        path: String,
        username: String,
        password: String,
    ): Result<AuthSession> =
        withContext(Dispatchers.IO) {
            runCatching {
                val base = normalizeUrl(serverUrl)
                val body = JSONObject()
                    .put("username", username.trim())
                    .put("password", password)
                    .put("device_name", "Android (${Build.MODEL})")
                    .put("client_info", "XDesk Android ${Build.VERSION.RELEASE}")
                    .toString()
                    .toRequestBody(jsonMedia)

                val req = Request.Builder()
                    .url("$base$path")
                    .post(body)
                    .build()

                clientFor(req.url).newCall(req).execute().use { resp ->
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) {
                        val err = runCatching { JSONObject(text).optString("error") }.getOrDefault("")
                        throw IllegalStateException(
                            when (err) {
                                "invalid_credentials" -> msgText(R.string.incorrect_username_or_password)
                                "registration_closed" -> msgText(R.string.registration_closed)
                                "username_already_exists" -> msgText(R.string.username_already_taken)
                                "invalid_username_or_password_min_6" -> msgText(R.string.invalid_credentials_length)
                                "too_many_requests" -> msgText(R.string.rate_limited)
                                else -> msgText(R.string.request_http, resp.code)
                            }
                        )
                    }
                    val obj = JSONObject(text)
                    val token = obj.getString("token")
                    val userObj = obj.optJSONObject("user")
                    val uname = userObj?.optString("username").orEmpty().ifBlank { username.trim() }
                    val isAdmin = userObj?.optBoolean("is_admin", false) ?: false
                    AuthSession(serverUrl = base, token = token, username = uname, isAdmin = isAdmin, userId = userObj?.optString("id").orEmpty())
                }
            }
        }

    suspend fun fetchAdminSettings(session: AuthSession): Result<AdminSettings> =
        withContext(Dispatchers.IO) {
            runCatching {
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/admin/settings")
                    .header("Authorization", "Bearer ${session.token}")
                    .get()
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.admin_load_http, resp.code))
                    val o = JSONObject(text)
                    AdminSettings(
                        registrationOpen = o.optBoolean("registration_open", true),
                        publicHost = o.optString("public_host"),
                        turnPublicPort = o.optString("turn_public_port"),
                    )
                }
            }
        }

    suspend fun patchAdminSettings(
        session: AuthSession,
        registrationOpen: Boolean? = null,
        publicHost: String? = null,
        turnPublicPort: String? = null,
    ): Result<AdminSettings> =
        withContext(Dispatchers.IO) {
            runCatching {
                val bodyObj = JSONObject()
                if (registrationOpen != null) bodyObj.put("registration_open", registrationOpen)
                if (publicHost != null) bodyObj.put("public_host", publicHost.trim())
                if (turnPublicPort != null) bodyObj.put("turn_public_port", turnPublicPort.trim())
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/admin/settings")
                    .header("Authorization", "Bearer ${session.token}")
                    .patch(bodyObj.toString().toRequestBody(jsonMedia))
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) {
                        val err = runCatching { JSONObject(text).optString("error") }.getOrDefault("")
                        throw IllegalStateException(
                            when (err) {
                                "invalid_turn_public_port" -> msgText(R.string.invalid_turn_port)
                                else -> msgText(R.string.admin_save_http, resp.code)
                            }
                        )
                    }
                    val o = JSONObject(text)
                    AdminSettings(
                        registrationOpen = o.optBoolean("registration_open", true),
                        publicHost = o.optString("public_host"),
                        turnPublicPort = o.optString("turn_public_port"),
                    )
                }
            }
        }

    private suspend fun updatePolicyRequest(
        session: AuthSession,
        path: String,
        method: String = "GET",
        payload: JSONObject? = null,
        expectedStatus: Int? = null,
    ): Result<JSONObject> = withContext(Dispatchers.IO) {
        runCatching {
            val request = Request.Builder()
                .url("${session.serverUrl}$path")
                .header("Authorization", "Bearer ${session.token}")
                .method(method, payload?.toString()?.toRequestBody(jsonMedia))
                .build()
            clientFor(request.url).newCall(request).execute().use { response ->
                if (!response.isSuccessful || (expectedStatus != null && response.code != expectedStatus)) {
                    throw UpdatePolicyHttpException(response.code)
                }
                val body = response.body?.string().orEmpty()
                if (response.code == 204 || body == "null") JSONObject() else JSONObject(body)
            }
        }
    }

    internal suspend fun fetchRemoteUpdateTask(session: AuthSession): Result<RemoteUpdateTask?> =
        updatePolicyRequest(session, "/api/update-device/task").mapCatching(RemoteUpdateTask::parse)

    internal suspend fun deviceUpdateTask(session: AuthSession, id: String): Result<RemoteUpdateTask?> =
        updatePolicyRequest(session, "/api/devices/${android.net.Uri.encode(id)}/update-task").mapCatching(RemoteUpdateTask::parse)

    internal suspend fun scheduleDeviceUpdate(session: AuthSession, id: String): Result<RemoteUpdateTask> =
        updatePolicyRequest(session, "/api/devices/${android.net.Uri.encode(id)}/update-task", "POST", JSONObject(), expectedStatus = 201)
            .mapCatching { response ->
                val task = RemoteUpdateTask.parse(response)
                check(task != null && task.queuedFor(id))
                task
            }

    internal suspend fun cancelDeviceUpdate(session: AuthSession, id: String, task: RemoteUpdateTask, endWaiting: Boolean) =
        updatePolicyRequest(session, "/api/devices/${android.net.Uri.encode(id)}/update-task/${task.id}" +
            if (endWaiting) "?end_waiting=1" else "", "DELETE")

    internal suspend fun reportRemoteUpdateTask(session: AuthSession, task: RemoteUpdateTask, status: String) =
        reportRemoteUpdateTask(session, task.id, status)

    internal suspend fun reportRemoteUpdateTask(session: AuthSession, id: String, status: String) =
        updatePolicyRequest(session, "/api/update-device/task/$id", "POST",
            JSONObject().put("status", status).put("version", com.xdesk.mobile.BuildConfig.VERSION_NAME)
                .put("build_code", com.xdesk.mobile.BuildConfig.VERSION_CODE))

    internal suspend fun fetchUpdatePolicies(session: AuthSession) =
        updatePolicyRequest(session, "/api/account/update-channel").mapCatching(UpdatePolicies::parse)

    internal suspend fun bindUpdateDevice(session: AuthSession, id: String, credential: String) =
        updatePolicyRequest(session, "/api/update-device/bind", "POST",
            JSONObject().put("device_id", id).put("device_credential", credential),
        ).mapCatching(UpdatePolicies::parse)

    internal suspend fun saveDefaultUpdateChannel(session: AuthSession, channel: UpdateChannel) =
        updatePolicyRequest(session, "/api/account/update-channel", "PATCH",
            JSONObject().put("update_channel", channel.wireName()),
        ).mapCatching(UpdatePolicies::parse)

    internal suspend fun saveDeviceUpdatePolicy(session: AuthSession, id: String, channel: String, locked: Boolean) =
        updatePolicyRequest(session, "/api/devices/${android.net.Uri.encode(id)}/update-channel", "PATCH",
            JSONObject().put("update_channel", channel).put("update_channel_locked", locked),
        ).mapCatching(UpdatePolicies::parse)

    internal suspend fun reportUpdatePolicy(session: AuthSession, channel: UpdateChannel, revision: Long) =
        updatePolicyRequest(session, "/api/update-device/receipt", "POST", JSONObject()
            .put("channel", channel.wireName()).put("revision", revision)
            .put("version", BuildConfig.VERSION_NAME).put("build_code", BuildConfig.VERSION_CODE))

    suspend fun registerMobileDevice(session: AuthSession, deviceId: String, allowRemote: Boolean = false): Result<Unit> =
        withContext(Dispatchers.IO) {
            runCatching {
                val body = JSONObject()
                    .put("id", deviceId)
                    .put("name", "Android (${Build.MODEL})")
                    .put("os", "Android ${Build.VERSION.RELEASE}")
                    .put("allow_remote_control", allowRemote)
                    .put("version", BuildConfig.VERSION_NAME)
                    .toString()
                    .toRequestBody(jsonMedia)
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/devices/register")
                    .header("Authorization", "Bearer ${session.token}")
                    .post(body)
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 403) {
                        val body = resp.body?.string().orEmpty()
                        if (runCatching { JSONObject(body).optString("error") }.getOrNull() == "device_owned_by_another_account") {
                            throw MobileDeviceOwnershipConflict()
                        }
                    }
                    if (!resp.isSuccessful) throw IllegalStateException("register failed (${resp.code})")
                }
            }
        }

    suspend fun listDevices(session: AuthSession): Result<List<DeviceItem>> =
        withContext(Dispatchers.IO) {
            runCatching {
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/devices")
                    .header("Authorization", "Bearer ${session.token}")
                    .get()
                    .build()

                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.devices_load_http, resp.code))
                    val arr = JSONObject(text).getJSONArray("devices")
                    buildList(arr.length()) {
                        for (i in 0 until arr.length()) {
                            val d = arr.getJSONObject(i)
                            val cpuVal = if (d.has("cpu_percent") && !d.isNull("cpu_percent")) d.optDouble("cpu_percent").takeIf { it in 0.0..100.0 } else null
                            val memVal = if (d.has("mem_percent") && !d.isNull("mem_percent")) d.optDouble("mem_percent").takeIf { it in 0.0..100.0 } else null
                            add(
                                DeviceItem(
                                    id = d.optString("id"),
                                    name = d.optString("name", msgText(R.string.unnamed_device)),
                                    os = d.optString("os"),
                                    gpu = d.optString("gpu"),
                                    resolution = d.optString("resolution"),
                                    refreshRate = d.optInt("refresh_rate", 0),
                                    codecs = d.optString("codecs"),
                                    version = d.optString("version"),
                                    notes = d.optString("notes"),
                                    macAddress = d.optString("mac_address"),
                                    lastSeenAt = d.optLong("last_seen_at", 0L),
                                    online = d.optBoolean("online", false),
                                    controllerOnline = d.optBoolean("controller_online", false),
                                    allowRemoteControl = d.optBoolean("allow_remote_control", false),
                                    privacyActive = d.optBoolean("privacy_active", true),
                                    cpuPercent = cpuVal,
                                    memPercent = memVal,
                                    groupName = d.optString("group_name"),
                                )
                            )
                        }
                    }
                }
            }
        }

    suspend fun updateDevice(
        session: AuthSession,
        deviceId: String,
        name: String? = null,
        groupName: String? = null,
        notes: String? = null,
    ): Result<Unit> =
        withContext(Dispatchers.IO) {
            runCatching {
                val obj = JSONObject()
                if (name != null) obj.put("name", name)
                if (groupName != null) obj.put("group_name", groupName)
                if (notes != null) obj.put("notes", notes)
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/devices/${android.net.Uri.encode(deviceId)}")
                    .header("Authorization", "Bearer ${session.token}")
                    .patch(obj.toString().toRequestBody(jsonMedia))
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.device_update_http, resp.code))
                }
            }
        }

    suspend fun deleteDevice(session: AuthSession, deviceId: String): Result<Unit> =
        withContext(Dispatchers.IO) {
            runCatching {
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/devices/${android.net.Uri.encode(deviceId)}")
                    .header("Authorization", "Bearer ${session.token}")
                    .delete()
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.device_remove_http, resp.code))
                }
            }
        }

    suspend fun sendDeviceCommand(session: AuthSession, deviceId: String, action: String): Result<Unit> =
        withContext(Dispatchers.IO) {
            runCatching {
                require(action == "reboot" || action == "shutdown")
                val body = JSONObject().put("action", action).toString().toRequestBody(jsonMedia)
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/devices/${android.net.Uri.encode(deviceId)}/command")
                    .header("Authorization", "Bearer ${session.token}")
                    .post(body)
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    if (!resp.isSuccessful) {
                        val text = resp.body?.string().orEmpty()
                        val err = runCatching { JSONObject(text).optString("error") }.getOrDefault("")
                        throw IllegalStateException(
                            when (err) {
                                "device_offline" -> msgText(R.string.device_is_offline)
                                "device_power_failed" -> msgText(R.string.device_power_failed)
                                "device_power_timeout" -> msgText(R.string.device_power_timeout)
                                "host_remote_control_disabled" -> msgText(R.string.hosting_disabled_on_this_device)
                                else -> msgText(R.string.command_http, resp.code)
                            }
                        )
                    }
                }
            }
        }

    suspend fun fetchPreviewJpeg(session: AuthSession, deviceId: String, refresh: Boolean = false): ByteArray? =
        previewSlots.withPermit {
            val q = if (refresh) "?refresh=1" else ""
            val req = runCatching {
                Request.Builder()
                    .url("${session.serverUrl}/api/devices/${android.net.Uri.encode(deviceId)}/preview$q")
                    .header("Authorization", "Bearer ${session.token}")
                    .build()
            }.getOrNull() ?: return@withPermit null
            suspendCancellableCoroutine<ByteArray?> { pending ->
                val call = clientFor(req.url).newCall(req)
                pending.invokeOnCancellation { call.cancel() }
                call.enqueue(object : Callback {
                    override fun onFailure(call: Call, e: IOException) = pending.resume(null)
                    override fun onResponse(call: Call, response: Response) {
                        val bytes = runCatching {
                            response.use { if (it.code == 200) it.body?.readPreviewBytes() else null }
                        }.getOrNull()
                        pending.resume(bytes)
                    }
                })
            }
        }

    suspend fun wakeDevice(session: AuthSession, deviceId: String): Result<Unit> =
        withContext(Dispatchers.IO) {
            runCatching {
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/devices/${android.net.Uri.encode(deviceId)}/wake")
                    .header("Authorization", "Bearer ${session.token}")
                    .post("{}".toRequestBody(jsonMedia))
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (!resp.isSuccessful) {
                        val text = resp.body?.string().orEmpty()
                        val err = runCatching { JSONObject(text).optString("error") }.getOrDefault("")
                        throw IllegalStateException(
                            when (err) {
                                "device_mac_unavailable" -> msgText(R.string.missing_mac)
                                "no_online_relay_host" -> msgText(R.string.missing_wake_relay)
                                "device_wake_failed" -> msgText(R.string.wake_failed)
                                "device_wake_timeout" -> msgText(R.string.wake_timeout)
                                else -> msgText(R.string.wake_http, resp.code)
                            }
                        )
                    }
                }
            }
        }

    suspend fun listAuditLogs(session: AuthSession, last: AuditLogItem? = null): Result<AuditLogPage> =
        withContext(Dispatchers.IO) {
            runCatching {
                val cursor = last?.let { "?before=${it.createdAt}&id=${it.id}" }.orEmpty()
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/audit-logs$cursor")
                    .header("Authorization", "Bearer ${session.token}")
                    .get()
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.audit_load_http, resp.code))
                    val page = JSONObject(text)
                    val arr = page.getJSONArray("logs")
                    val logs = buildList(arr.length()) {
                        for (i in 0 until arr.length()) {
                            val o = arr.getJSONObject(i)
                            add(
                                AuditLogItem(
                                    id = o.getLong("id"),
                                    deviceId = o.optString("device_id"),
                                    deviceName = o.optString("device_name"),
                                    sourceDevice = o.optString("source_device"),
                                    action = o.optString("action"),
                                    remoteIp = o.optString("remote_ip"),
                                    detail = o.optString("detail"),
                                    createdAt = o.optLong("created_at", 0L),
                                )
                            )
                        }
                    }
                    AuditLogPage(logs, logs.isNotEmpty() && page.optBoolean("more"))
                }
            }
        }

    suspend fun listSessions(session: AuthSession): Result<Pair<List<SessionItem>, String>> =
        withContext(Dispatchers.IO) {
            runCatching {
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/auth/sessions")
                    .header("Authorization", "Bearer ${session.token}")
                    .get()
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.sessions_load_http, resp.code))
                    val root = JSONObject(text)
                    val curId = root.optString("current_session_id")
                    val arr = root.optJSONArray("sessions")
                    val list = buildList {
                        if (arr != null) {
                            for (i in 0 until arr.length()) {
                                val o = arr.getJSONObject(i)
                                add(
                                    SessionItem(
                                        id = o.optString("id"),
                                        deviceName = if (o.isNull("device_name")) "" else o.optString("device_name"),
                                        userAgent = o.optString("user_agent"),
                                        createdAt = o.optLong("created_at", 0L),
                                        lastSeenAt = o.optLong("last_seen_at", 0L),
                                    )
                                )
                            }
                        }
                    }
                    list to curId
                }
            }
        }

    suspend fun revokeSession(session: AuthSession, sessionId: String): Result<Unit> =
        withContext(Dispatchers.IO) {
            runCatching {
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/auth/sessions/$sessionId")
                    .header("Authorization", "Bearer ${session.token}")
                    .delete()
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.session_revoke_http, resp.code))
                }
            }
        }

    suspend fun changePassword(session: AuthSession, currentPassword: String, newPassword: String): Result<Unit> =
        withContext(Dispatchers.IO) {
            runCatching {
                val body = JSONObject()
                    .put("current_password", currentPassword)
                    .put("new_password", newPassword)
                    .toString()
                    .toRequestBody(jsonMedia)
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/auth/password")
                    .header("Authorization", "Bearer ${session.token}")
                    .post(body)
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) {
                        val text = resp.body?.string().orEmpty()
                        val err = runCatching { JSONObject(text).optString("error") }.getOrDefault("")
                        if (err == "invalid_current_password") throw IllegalStateException(msgText(R.string.incorrect_current_password))
                        throw SecurityException("unauthorized")
                    }
                    if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.password_change_http, resp.code))
                }
            }
        }

    suspend fun accountPreferenceRequest(
        session: AuthSession, path: String, patch: JSONObject? = null, method: String = if (patch == null) "GET" else "PATCH",
    ): JSONObject =
        withContext(Dispatchers.IO) {
            val request = Request.Builder().url("${session.serverUrl}$path")
                .header("Authorization", "Bearer ${session.token}")
            request.method(method, patch?.toString()?.toRequestBody(jsonMedia))
            val built = request.build()
            clientFor(built.url).newCall(built).execute().use { response ->
                if (response.code == 401) throw AccountSessionExpired()
                val body = response.body?.string().orEmpty()
                if (!response.isSuccessful) {
                    val reason = runCatching { JSONObject(body).optString("error") }.getOrDefault("")
                    val message = when (reason) {
                        "invalid_preference", "invalid_json" -> msgText(R.string.account_sync_invalid_preference)
                        "account_template_not_found", "device_not_found" -> msgText(R.string.account_sync_item_missing)
                        "account_template_changed" -> msgText(R.string.account_sync_item_changed)
                        "account_template_limit" -> msgText(R.string.account_sync_item_limit)
                        else -> msgText(R.string.request_http, response.code)
                    }
                    throw IllegalStateException(message)
                }
                JSONObject(body)
            }
        }

    private suspend fun fetchWSTicket(session: AuthSession): Result<String> =
        withContext(Dispatchers.IO) {
            runCatching {
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/auth/ws-ticket")
                    .header("Authorization", "Bearer ${session.token}")
                    .post("{}".toRequestBody(jsonMedia))
                    .build()
                clientFor(req.url).newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) throw IllegalStateException("ws-ticket http ${resp.code}")
                    JSONObject(text).optString("ticket")
                }
            }
        }

    internal suspend fun workspace(session: AuthSession, device: String, appId: String? = null) =
        clientFor(session.serverUrl).workspaceRequest(session, device, appId)

    // Do not send or consume state before a valid controller greeting.
    suspend fun watchDeviceStatus(
        session: AuthSession,
        deviceId: String,
        onAccountSync: (Long?, Boolean) -> Unit = { _, _ -> },
        onDeviceStatusChanged: (privateDeviceId: String?) -> Unit,
    ): Boolean {
        val ticket = fetchWSTicket(session).getOrNull()?.takeIf { it.isNotBlank() } ?: return true
        val wsBase = session.serverUrl
            .replaceFirst("https://", "wss://")
            .replaceFirst("http://", "ws://")
        val url = "$wsBase$CONTROLLER_PATH&ticket=$ticket&mobile_device_id=${android.net.Uri.encode(deviceId)}"
        val req = Request.Builder().url(url).build()
        val closed = CompletableDeferred<Boolean>()
        val socket = clientFor(req.url).newWebSocket(
            req,
            object : WebSocketListener() {
                private var ready = false

                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (closed.isCompleted) return
                    val event = runCatching { JSONObject(text) }.getOrNull()
                    val type = event?.optString("type")
                    if (!ready) {
                        if (!isSignalingGreeting(event?.opt("type"), event?.opt("to"))) {
                            closed.complete(false)
                            return
                        }
                        ready = true
                        onAccountSync(null, false)
                        onDeviceStatusChanged(null)
                        return
                    }
                    if (event == null) return
                    when (type) {
                        "account.sync" -> onAccountSync(event.optLong("sync_rev"), event.optString("scope") == "all")
                        "device.status" -> onDeviceStatusChanged(
                            event.optString("device_id").takeIf { it.isNotBlank() && event.optBoolean("privacy_active") }
                        )
                        "device.update_policy" -> onDeviceStatusChanged(null)
                    }
                }

                override fun onMessage(webSocket: WebSocket, bytes: okio.ByteString) {
                    if (!ready) closed.complete(false)
                }

                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(code, null)
                    closed.complete(true)
                }

                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    closed.complete(true)
                }
            },
        )
        return try {
            closed.await()
        } finally {
            socket.cancel()
        }
    }
}
