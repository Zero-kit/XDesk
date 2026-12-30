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
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.sync.withPermit
import okhttp3.Call
import okhttp3.Callback
import okhttp3.ConnectionSpec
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
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import java.util.concurrent.TimeUnit

internal class UpdatePolicyHttpException(val status: Int, val code: String = "") :
    IllegalStateException(msgText(if (code == "update_task_channel_mismatch") R.string.remote_update_channel_mismatch else R.string.operation_failed))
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

internal fun cleartextMatchesServer(server: String, url: HttpUrl): Boolean {
    val saved = server.toHttpUrlOrNull() ?: return false
    if (saved.isHttps || url.isHttps || saved.host != url.host || saved.port != url.port) return false
    val basePath = saved.encodedPath.trimEnd('/')
    return url.encodedPath == basePath || url.encodedPath.startsWith("$basePath/")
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
        (initialized == null || initialized is Boolean) && registrationOpen is Boolean) { "Invalid XDesk health response" }
    return HealthInfo("ok", version, rttMs, registrationOpen)
}

class XDeskApi(
    private val cleartextServer: () -> String = { "" },
    private val serverPin: () -> ServerPin? = { null },
) {
    private val jsonMedia = "application/json; charset=utf-8".toMediaType()
    private val previewSlots = Semaphore(3)
    private val mobileRegistration = Mutex()
    private val baseClient = OkHttpClient.Builder()
        // The API and its WebSockets use only the configured origin. Never
        // forward credentials or a signaling ticket to a redirect target.
        .followRedirects(false)
        .connectionSpecs(listOf(ConnectionSpec.MODERN_TLS))
        .addInterceptor { chain ->
            chain.proceed(chain.request().newBuilder()
                .header("Accept-Language", com.xdesk.mobile.messageLocale().toLanguageTag())
                .build())
        }
        .connectTimeout(6, TimeUnit.SECONDS)
        .readTimeout(10, TimeUnit.SECONDS)
        .build()

    // The platform policy permits dynamic self-hosted addresses. Only these
    // clients can use cleartext, with a saved server or a one-shot health test.
    private val cleartextClient = baseClient.newBuilder()
        .connectionSpecs(listOf(ConnectionSpec.CLEARTEXT))
        .addInterceptor { chain ->
            if (!cleartextMatchesServer(cleartextServer(), chain.request().url)) {
                throw IOException(msgText(R.string.server_http_confirmation_required))
            }
            chain.proceed(chain.request())
        }.build()
    private val healthDraftClient = baseClient.newBuilder()
        .connectionSpecs(listOf(ConnectionSpec.CLEARTEXT))
        .build()

    private val tlsLock = Any()
    private var cachedPin: ServerPin? = null
    private var cachedPinnedClient: OkHttpClient? = null

    private fun evictIdleConnections(client: OkHttpClient) {
        // Closing an idle TLS socket can write close_notify. OkHttp's worker
        // executor keeps that network operation off Compose's main thread.
        baseClient.dispatcher.executorService.execute { client.connectionPool.evictAll() }
    }

    private fun clientFor(url: HttpUrl): OkHttpClient {
        if (!url.isHttps) return cleartextClient
        return synchronized(tlsLock) {
            val pin = serverPin()
            if (pin != cachedPin) {
                cachedPinnedClient?.let(::evictIdleConnections)
                cachedPinnedClient = pin?.let { buildPinnedClient(baseClient, it) }
                cachedPin = pin
            }
            if (pin != null && pin.matches(url)) checkNotNull(cachedPinnedClient) else baseClient
        }
    }

    private fun clientFor(rawUrl: String): OkHttpClient {
        val httpUrl = rawUrl.replaceFirst("wss://", "https://").replaceFirst("ws://", "http://").toHttpUrlOrNull()
        return if (httpUrl != null) clientFor(httpUrl) else baseClient
    }

    private fun authorizedRequest(session: AuthSession, path: String): Request.Builder =
        Request.Builder()
            .url("${session.serverUrl}$path")
            .header("Authorization", "Bearer ${session.token}")

    private fun <T> executeAuthorized(
        session: AuthSession,
        path: String,
        method: String = "GET",
        payload: JsonObject? = null,
        read: (Response) -> T,
    ): T {
        val request = authorizedRequest(session, path)
            .method(method, payload?.toString()?.toRequestBody(jsonMedia))
            .build()
        return clientFor(request.url).newCall(request).execute().use(read)
    }

    private suspend fun <T> authorizedResult(
        session: AuthSession,
        path: String,
        method: String,
        payload: JsonObject?,
        read: (Response) -> T,
    ): Result<T> = withContext(Dispatchers.IO) {
        runCatching { executeAuthorized(session, path, method, payload, read) }
    }

    private suspend fun <T> authenticatedResult(
        session: AuthSession,
        path: String,
        method: String = "GET",
        payload: JsonObject? = null,
        read: (Response) -> T,
    ): Result<T> = authorizedResult(session, path, method, payload) { response ->
        if (response.code == 401) throw SecurityException("unauthorized")
        read(response)
    }

    private fun normalizeUrl(raw: String): String =
        requireNotNull(normalizeServerUrl(raw)) { msgText(R.string.server_address_invalid) }

    suspend fun fetchHealth(serverUrl: String, draft: Boolean = false, pin: ServerPin? = null): Result<HealthInfo> {
        val request = runCatching {
            Request.Builder().url("${normalizeUrl(serverUrl)}/api/health").build()
        }.getOrElse { return Result.failure(it) }
        val activeClient = when {
            !draft -> clientFor(request.url)
            !request.url.isHttps -> healthDraftClient
            pin == null -> baseClient
            pin.matches(request.url) -> buildPinnedClient(baseClient, pin)
            else -> return Result.failure(IOException("Certificate pin does not match the draft"))
        }
        val start = android.os.SystemClock.elapsedRealtime()
        return try {
            withTimeoutOrNull(5_000L) {
                suspendCancellableCoroutine<Result<HealthInfo>> { pending ->
                    val call = activeClient.newCall(request)
                    pending.invokeOnCancellation { call.cancel() }
                    call.enqueue(object : Callback {
                        override fun onFailure(call: Call, e: IOException) = pending.resume(Result.failure(e))

                        override fun onResponse(call: Call, response: Response) {
                            pending.resume(runCatching {
                                response.use {
                                    check(it.isSuccessful) { "health http ${it.code}" }
                                    val obj = parseApiObject(it.body.string())
                                    verifiedHealth(
                                        obj.text("status"), obj.text("version"),
                                        obj.flag("initialized"), obj.flag("registration_open"),
                                        android.os.SystemClock.elapsedRealtime() - start,
                                    ).copy(
                                        buildSha256 = obj.text("build_sha256")?.takeIf { hash -> hash.matches(Regex("[a-f0-9]{64}")) },
                                        schemaVersion = obj.int("schema_version").takeIf { version -> version > 0 },
                                    )
                                }
                            })
                        }
                    })
                }
            } ?: Result.failure(SocketTimeoutException("XDesk health check timed out"))
        } finally {
            if (draft && pin != null && activeClient !== baseClient) {
                evictIdleConnections(activeClient)
            }
        }
    }

    suspend fun login(serverUrl: String, username: String, password: String, code: String = ""): Result<AuthSession> =
        authenticate(serverUrl, "/api/auth/login", username, password, code)

    suspend fun register(serverUrl: String, username: String, password: String, setupToken: String = ""): Result<AuthSession> =
        authenticate(serverUrl, "/api/auth/register", username, password, setupToken = setupToken)

    private suspend fun authenticate(
        serverUrl: String,
        path: String,
        username: String,
        password: String,
        code: String = "",
        setupToken: String = "",
    ): Result<AuthSession> =
        withContext(Dispatchers.IO) {
            runCatching {
                passwordError(password, creating = path == "/api/auth/register")?.let { error(msgText(it)) }
                val base = normalizeUrl(serverUrl)
                val body = buildJsonObject {
                    put("username", username.trim())
                    put("password", password)
                    if (code.isNotBlank()) put("code", code.trim())
                    if (setupToken.isNotBlank()) put("setup_token", setupToken.trim())
                    put("device_name", "Android (${Build.MODEL})")
                    put("client_info", "XDesk Android ${Build.VERSION.RELEASE}")
                }
                    .toString()
                    .toRequestBody(jsonMedia)

                val req = Request.Builder()
                    .url("$base$path")
                    .post(body)
                    .build()

                clientFor(req.url).newCall(req).execute().use { resp ->
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) {
                        val err = runCatching { parseApiObject(text).string("error") }.getOrDefault("")
                        throw IllegalStateException(
                            when (err) {
                                "factor_required", "invalid_factor" -> msgText(R.string.factor_required)
                                "invalid_credentials" -> msgText(R.string.incorrect_username_or_password)
                                "registration_closed" -> msgText(if (setupToken.isBlank()) R.string.registration_closed else R.string.setup_unavailable)
                                "username_already_exists" -> msgText(R.string.username_already_taken)
                                "password_min_15" -> msgText(R.string.password_too_short)
                                "username_too_short", "invalid_username_or_password_min_6" -> msgText(R.string.invalid_credentials_length)
                                "password_max_72_bytes" -> msgText(R.string.password_max_bytes)
                                "too_many_requests" -> msgText(R.string.rate_limited)
                                else -> msgText(R.string.request_http, resp.code)
                            }
                        )
                    }
                    val obj = parseApiObject(text)
                    val token = requireNotNull(obj.text("token"))
                    val userObj = obj["user"] as? JsonObject
                    val uname = userObj?.string("username").orEmpty().ifBlank { username.trim() }
                    val isAdmin = userObj?.boolean("is_admin", false) ?: false
                    AuthSession(serverUrl = base, token = token, username = uname, isAdmin = isAdmin, userId = userObj?.string("id").orEmpty())
                }
            }
        }

    suspend fun fetchAdminSettings(session: AuthSession): Result<AdminSettings> =
        authenticatedResult(session, "/api/admin/settings") { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.admin_load_http, resp.code))
            val o = parseApiObject(text)
            AdminSettings(
                registrationOpen = o.boolean("registration_open", true),
                publicHost = o.string("public_host"),
                turnPublicPort = o.string("turn_public_port"),
            )
        }

    suspend fun patchAdminSettings(
        session: AuthSession,
        registrationOpen: Boolean? = null,
        publicHost: String? = null,
        turnPublicPort: String? = null,
    ): Result<AdminSettings> {
        val bodyObj = buildJsonObject {
            if (registrationOpen != null) put("registration_open", registrationOpen)
            if (publicHost != null) put("public_host", publicHost.trim())
            if (turnPublicPort != null) put("turn_public_port", turnPublicPort.trim())
        }
        return authenticatedResult(session, "/api/admin/settings", "PATCH", bodyObj) { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) {
                val err = runCatching { parseApiObject(text).string("error") }.getOrDefault("")
                throw IllegalStateException(
                    when (err) {
                        "invalid_turn_public_port" -> msgText(R.string.invalid_turn_port)
                        else -> msgText(R.string.admin_save_http, resp.code)
                    }
                )
            }
            val o = parseApiObject(text)
            AdminSettings(
                registrationOpen = o.boolean("registration_open", true),
                publicHost = o.string("public_host"),
                turnPublicPort = o.string("turn_public_port"),
            )
        }
    }

    private suspend fun updatePolicyRequest(
        session: AuthSession,
        path: String,
        method: String = "GET",
        payload: JsonObject? = null,
        expectedStatus: Int? = null,
    ): Result<JsonObject> = authorizedResult(session, path, method, payload) { response ->
        if (!response.isSuccessful || (expectedStatus != null && response.code != expectedStatus)) {
            val code = runCatching { parseApiObject(response.body?.string().orEmpty()).string("error") }
                .getOrDefault("")
            throw UpdatePolicyHttpException(response.code, code)
        }
        val body = response.body?.string().orEmpty()
        if (response.code == 204 || body.trim() == "null") buildJsonObject {} else parseApiObject(body)
    }

    internal suspend fun fetchRemoteUpdateTask(session: AuthSession): Result<RemoteUpdateTask?> =
        updatePolicyRequest(session, "/api/update-device/task").mapCatching(RemoteUpdateTask::parse)

    internal suspend fun deviceUpdateTask(session: AuthSession, id: String): Result<RemoteUpdateTask?> =
        updatePolicyRequest(session, "/api/devices/${android.net.Uri.encode(id)}/update-task").mapCatching(RemoteUpdateTask::parse)

    internal suspend fun scheduleDeviceUpdate(session: AuthSession, id: String): Result<RemoteUpdateTask> =
        updatePolicyRequest(session, "/api/devices/${android.net.Uri.encode(id)}/update-task", "POST", buildJsonObject {}, expectedStatus = 201)
            .mapCatching { response ->
                val task = RemoteUpdateTask.parse(response)
                check(task != null && task.queuedFor(id))
                task
            }

    internal suspend fun cancelDeviceUpdate(session: AuthSession, id: String, task: RemoteUpdateTask, endWaiting: Boolean) =
        updatePolicyRequest(session, "/api/devices/${android.net.Uri.encode(id)}/update-task/${task.id}" +
            if (endWaiting) "?end_waiting=1" else "", "DELETE")

    internal suspend fun reportRemoteUpdateTask(session: AuthSession, task: RemoteUpdateTask, status: String, error: String = "") =
        reportRemoteUpdateTask(session, task.id, status, error)

    internal suspend fun reportRemoteUpdateTask(session: AuthSession, id: String, status: String, error: String = "") =
        updatePolicyRequest(session, "/api/update-device/task/$id", "POST",
            buildJsonObject {
                put("status", status)
                put("version", com.xdesk.mobile.BuildConfig.VERSION_NAME)
                put("build_code", com.xdesk.mobile.BuildConfig.VERSION_CODE)
                put("error", error)
            })

    internal suspend fun fetchUpdatePolicies(session: AuthSession) =
        updatePolicyRequest(session, "/api/account/update-channel").mapCatching(UpdatePolicies::parse)

    internal suspend fun bindUpdateDevice(session: AuthSession, id: String, credential: String) =
        updatePolicyRequest(session, "/api/update-device/bind", "POST",
            buildJsonObject {
                put("device_id", id)
                put("device_credential", credential)
            },
        ).mapCatching(UpdatePolicies::parse)

    internal suspend fun saveDefaultUpdateChannel(session: AuthSession, channel: UpdateChannel) =
        updatePolicyRequest(session, "/api/account/update-channel", "PATCH",
            buildJsonObject {
                put("update_channel", channel.wireName())
            },
        ).mapCatching(UpdatePolicies::parse)

    internal suspend fun saveDeviceUpdatePolicy(session: AuthSession, id: String, channel: String, locked: Boolean) =
        updatePolicyRequest(session, "/api/devices/${android.net.Uri.encode(id)}/update-channel", "PATCH",
            buildJsonObject {
                put("update_channel", channel)
                put("update_channel_locked", locked)
            },
        ).mapCatching(UpdatePolicies::parse)

    internal suspend fun reportUpdatePolicy(session: AuthSession, channel: UpdateChannel, revision: Long) =
        updatePolicyRequest(session, "/api/update-device/receipt", "POST", buildJsonObject {
                put("channel", channel.wireName())
                put("revision", revision)
                put("version", BuildConfig.VERSION_NAME)
                put("build_code", BuildConfig.VERSION_CODE)
            })

    suspend fun registerMobileDevice(session: AuthSession, deviceId: String, allowRemote: Boolean = false): Result<Unit> = mobileRegistration.withLock {
        val body = buildJsonObject {
            put("id", deviceId)
            put("name", "Android (${Build.MODEL})")
            put("os", "Android ${Build.VERSION.RELEASE}")
            put("allow_remote_control", allowRemote)
            put("version", BuildConfig.VERSION_NAME)
        }
        authenticatedResult(session, "/api/devices/register", "POST", body) { resp ->
            if (resp.code == 403) {
                val body = resp.body?.string().orEmpty()
                if (runCatching { parseApiObject(body).string("error") }.getOrNull() == "device_owned_by_another_account") {
                    throw MobileDeviceOwnershipConflict()
                }
            }
            if (!resp.isSuccessful) throw IllegalStateException("register failed (${resp.code})")
        }
    }

    suspend fun listDevices(session: AuthSession): Result<List<DeviceItem>> =
        authenticatedResult(session, "/api/devices") { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.devices_load_http, resp.code))
            val arr = parseApiObject(text).getValue("devices").jsonArray
            buildList(arr.size) {
                for (i in 0 until arr.size) {
                    val d = arr[i].jsonObject
                    val cpuVal = d.double("cpu_percent")?.takeIf { it in 0.0..100.0 }
                    val memVal = d.double("mem_percent")?.takeIf { it in 0.0..100.0 }
                    add(
                        DeviceItem(
                            id = d.string("id"),
                            name = d.string("name", msgText(R.string.unnamed_device)),
                            os = d.string("os"),
                            gpu = d.string("gpu"),
                            resolution = d.string("resolution"),
                            refreshRate = d.int("refresh_rate", 0),
                            codecs = d.string("codecs"),
                            version = d.string("version"),
                            notes = d.string("notes"),
                            macAddress = d.string("mac_address"),
                            lastSeenAt = d.long("last_seen_at") ?: 0L,
                            online = d.boolean("online", false),
                            controllerOnline = d.boolean("controller_online", false),
                            allowRemoteControl = d.boolean("allow_remote_control", false),
                            privacyActive = d.boolean("privacy_active", true),
                            cpuPercent = cpuVal,
                            memPercent = memVal,
                            groupName = d.string("group_name"),
                        )
                    )
                }
            }
        }

    suspend fun updateDevice(
        session: AuthSession,
        deviceId: String,
        name: String? = null,
        groupName: String? = null,
        notes: String? = null,
    ): Result<Unit> {
        val obj = buildJsonObject {
            if (name != null) put("name", name)
            if (groupName != null) put("group_name", groupName)
            if (notes != null) put("notes", notes)
        }
        return authenticatedResult(session, "/api/devices/${android.net.Uri.encode(deviceId)}", "PATCH", obj) { resp ->
            if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.device_update_http, resp.code))
        }
    }

    suspend fun deleteDevice(session: AuthSession, deviceId: String): Result<Unit> =
        authenticatedResult(session, "/api/devices/${android.net.Uri.encode(deviceId)}", "DELETE") { resp ->
            if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.device_remove_http, resp.code))
        }

    suspend fun sendDeviceCommand(session: AuthSession, deviceId: String, action: String): Result<Unit> {
        if (action != "reboot" && action != "shutdown") {
            return Result.failure(IllegalArgumentException("Unsupported device command"))
        }
        val body = buildJsonObject { put("action", action) }
        return authenticatedResult(session, "/api/devices/${android.net.Uri.encode(deviceId)}/command", "POST", body) { resp ->
            if (!resp.isSuccessful) {
                val text = resp.body?.string().orEmpty()
                val err = runCatching { parseApiObject(text).string("error") }.getOrDefault("")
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

    suspend fun fetchPreviewJpeg(session: AuthSession, deviceId: String, refresh: Boolean = false): ByteArray? =
        previewSlots.withPermit {
            val q = if (refresh) "?refresh=1" else ""
            val req = runCatching {
                authorizedRequest(session, "/api/devices/${android.net.Uri.encode(deviceId)}/preview$q").build()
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
        authenticatedResult(session, "/api/devices/${android.net.Uri.encode(deviceId)}/wake", "POST", buildJsonObject {}) { resp ->
            if (!resp.isSuccessful) {
                val text = resp.body?.string().orEmpty()
                val err = runCatching { parseApiObject(text).string("error") }.getOrDefault("")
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

    suspend fun listAuditLogs(session: AuthSession, last: AuditLogItem? = null): Result<AuditLogPage> {
        val cursor = last?.let { "?before=${it.createdAt}&id=${it.id}" }.orEmpty()
        return authenticatedResult(session, "/api/audit-logs$cursor") { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.audit_load_http, resp.code))
            val page = parseApiObject(text)
            val arr = page.getValue("logs").jsonArray
            val logs = buildList(arr.size) {
                for (i in 0 until arr.size) {
                    val o = arr[i].jsonObject
                    add(
                        AuditLogItem(
                            id = requireNotNull(o.long("id")),
                            deviceId = o.string("device_id"),
                            deviceName = o.string("device_name"),
                            sourceDevice = o.string("source_device"),
                            action = o.string("action"),
                            remoteIp = o.string("remote_ip"),
                            detail = o.string("detail"),
                            createdAt = o.long("created_at") ?: 0L,
                        )
                    )
                }
            }
            AuditLogPage(logs, logs.isNotEmpty() && page.boolean("more"))
        }
    }

    suspend fun listSessions(session: AuthSession): Result<Pair<List<SessionItem>, String>> =
        authenticatedResult(session, "/api/auth/sessions") { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.sessions_load_http, resp.code))
            val root = parseApiObject(text)
            val curId = root.string("current_session_id")
            val arr = root["sessions"] as? JsonArray
            val list = buildList {
                if (arr != null) {
                    for (i in 0 until arr.size) {
                        val o = arr[i].jsonObject
                        add(
                            SessionItem(
                                id = o.string("id"),
                                deviceName = o.string("device_name"),
                                userAgent = o.string("user_agent"),
                                createdAt = o.long("created_at") ?: 0L,
                                lastSeenAt = o.long("last_seen_at") ?: 0L,
                            )
                        )
                    }
                }
            }
            list to curId
        }

    suspend fun revokeSession(session: AuthSession, sessionId: String): Result<Unit> =
        authenticatedResult(session, "/api/auth/sessions/${android.net.Uri.encode(sessionId)}", "DELETE") { resp ->
            if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.session_revoke_http, resp.code))
        }

    suspend fun revokeCurrentSession(session: AuthSession): Result<Unit> {
        val id = listSessions(session).getOrElse {
            return if (it is SecurityException) Result.success(Unit) else Result.failure(it)
        }.second
        if (id.isBlank()) return Result.failure(IllegalStateException(msgText(R.string.operation_failed)))
        return revokeSession(session, id).recoverCatching { if (it !is SecurityException) throw it }
    }

    suspend fun changePassword(session: AuthSession, currentPassword: String, newPassword: String): Result<Unit> {
        passwordError(newPassword, creating = true)?.let { return Result.failure(IllegalArgumentException(msgText(it))) }
        val body = buildJsonObject {
            put("current_password", currentPassword)
            put("new_password", newPassword)
        }
        return authorizedResult(session, "/api/auth/password", "POST", body) { resp ->
            if (resp.code == 401) {
                val text = resp.body?.string().orEmpty()
                val err = runCatching { parseApiObject(text).string("error") }.getOrDefault("")
                if (err == "invalid_current_password") throw IllegalStateException(msgText(R.string.incorrect_current_password))
                throw SecurityException("unauthorized")
            }
            if (!resp.isSuccessful) throw IllegalStateException(msgText(R.string.password_change_http, resp.code))
        }
    }

    suspend fun accountPreferenceRequest(
        session: AuthSession, path: String, patch: JsonObject? = null, method: String = if (patch == null) "GET" else "PATCH",
    ): JsonObject = withContext(Dispatchers.IO) {
        executeAuthorized(session, path, method, patch) { response ->
            if (response.code == 401) throw AccountSessionExpired()
            val body = response.body?.string().orEmpty()
            if (!response.isSuccessful) {
                val reason = runCatching { parseApiObject(body).string("error") }.getOrDefault("")
                val message = when (reason) {
                    "invalid_preference", "invalid_json" -> msgText(R.string.account_sync_invalid_preference)
                    "account_template_not_found", "device_not_found" -> msgText(R.string.account_sync_item_missing)
                    "account_template_changed" -> msgText(R.string.account_sync_item_changed)
                    "account_template_limit" -> msgText(R.string.account_sync_item_limit)
                    else -> msgText(R.string.request_http, response.code)
                }
                throw IllegalStateException(message)
            }
            parseApiObject(body)
        }
    }

    private suspend fun fetchWSTicket(session: AuthSession): Result<String> =
        authenticatedResult(session, "/api/auth/ws-ticket", "POST", buildJsonObject {}) { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw IllegalStateException("ws-ticket http ${resp.code}")
            parseApiObject(text).string("ticket")
        }

    internal suspend fun accountPairing(session: AuthSession, device: String): String =
        clientFor(session.serverUrl).accountPairingRequest(session, device)

    internal suspend fun workspace(session: AuthSession, device: String, endpointKey: String, appId: String? = null) =
        clientFor(session.serverUrl).workspaceRequest(session, device, endpointKey, appId)

    // Do not send or consume state before a valid controller greeting.
    suspend fun watchDeviceStatus(
        session: AuthSession,
        deviceId: String,
        onAccountSync: (Long?, Boolean) -> Unit = { _, _ -> },
        onDeviceStatusChanged: (privateDeviceId: String?) -> Unit,
    ): Boolean {
        val ticket = fetchWSTicket(session).getOrElse {
            if (it is SecurityException) throw it
            return true
        }.takeIf { it.isNotBlank() } ?: return true
        val wsBase = session.serverUrl
            .replaceFirst("https://", "wss://")
            .replaceFirst("http://", "ws://")
        val url = "$wsBase$CONTROLLER_PATH&ticket=$ticket&mobile_device_id=${android.net.Uri.encode(deviceId)}"
        val req = Request.Builder().url(url).build()
        val closed = CompletableDeferred<Boolean>()
        val greetingFinished = CompletableDeferred<Unit>()
        val socket = clientFor(req.url).newBuilder().pingInterval(25, TimeUnit.SECONDS).build().newWebSocket(
            req,
            object : WebSocketListener() {
                private var ready = false

                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (closed.isCompleted) return
                    val event = runCatching { parseApiObject(text) }.getOrNull()
                    val type = event?.string("type")
                    if (!ready) {
                        if (!isSignalingGreeting(event?.text("type"), event?.text("to"))) {
                            greetingFinished.complete(Unit)
                            closed.complete(false)
                            return
                        }
                        ready = true
                        greetingFinished.complete(Unit)
                        onAccountSync(null, false)
                        onDeviceStatusChanged(null)
                        return
                    }
                    if (event == null) return
                    when (type) {
                        "account.sync" -> onAccountSync(event.long("sync_rev") ?: 0L, event.string("scope") == "all")
                        "device.status" -> onDeviceStatusChanged(
                            event.string("device_id").takeIf { it.isNotBlank() && event.boolean("privacy_active") }
                        )
                        "device.update_policy" -> onDeviceStatusChanged(null)
                    }
                }

                override fun onMessage(webSocket: WebSocket, bytes: okio.ByteString) {
                    if (!ready) {
                        greetingFinished.complete(Unit)
                        closed.complete(false)
                    }
                }

                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(code, null)
                    greetingFinished.complete(Unit)
                    closed.complete(true)
                }

                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    // An expired single-use ticket also fails the upgrade.
                    // The next ticket request determines whether login expired.
                    closed.complete(true)
                    greetingFinished.complete(Unit)
                }
            },
        )
        return try {
            if (withTimeoutOrNull(15_000L) { greetingFinished.await() } == null) true
            else closed.await()
        } finally {
            socket.cancel()
        }
    }
}
