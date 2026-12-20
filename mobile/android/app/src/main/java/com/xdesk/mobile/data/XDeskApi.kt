package com.xdesk.mobile.data

import android.os.Build
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONObject
import java.util.concurrent.TimeUnit

class XDeskApi {
    private val jsonMedia = "application/json; charset=utf-8".toMediaType()
    private val client = OkHttpClient.Builder()
        .connectTimeout(6, TimeUnit.SECONDS)
        .readTimeout(10, TimeUnit.SECONDS)
        .build()

    private fun normalizeUrl(raw: String): String {
        val t = raw.trim().trimEnd('/')
        return if (t.startsWith("http://") || t.startsWith("https://")) t else "https://$t"
    }

    suspend fun login(serverUrl: String, username: String, password: String): Result<AuthSession> =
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
                    .url("$base/api/auth/login")
                    .post(body)
                    .build()

                client.newCall(req).execute().use { resp ->
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) {
                        val err = runCatching { JSONObject(text).optString("error") }.getOrDefault("")
                        throw IllegalStateException(
                            when (err) {
                                "invalid_credentials" -> "账号或密码错误"
                                "too_many_requests" -> "请求过于频繁，请稍后再试"
                                else -> "登录失败 (${resp.code})"
                            }
                        )
                    }
                    val obj = JSONObject(text)
                    val token = obj.getString("token")
                    val uname = obj.optJSONObject("user")?.optString("username").orEmpty().ifBlank { username.trim() }
                    AuthSession(serverUrl = base, token = token, username = uname)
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

                client.newCall(req).execute().use { resp ->
                    if (resp.code == 401) throw SecurityException("unauthorized")
                    val text = resp.body?.string().orEmpty()
                    if (!resp.isSuccessful) throw IllegalStateException("获取设备列表失败 (${resp.code})")
                    val arr = JSONObject(text).optJSONArray("devices") ?: return@use emptyList()
                    buildList(arr.length()) {
                        for (i in 0 until arr.length()) {
                            val d = arr.getJSONObject(i)
                            val cpuVal = if (d.has("cpu_percent") && !d.isNull("cpu_percent")) d.optDouble("cpu_percent") else null
                            val memVal = if (d.has("mem_percent") && !d.isNull("mem_percent")) d.optDouble("mem_percent") else null
                            add(
                                DeviceItem(
                                    id = d.optString("id"),
                                    name = d.optString("name", "未命名设备"),
                                    os = d.optString("os"),
                                    gpu = d.optString("gpu"),
                                    resolution = d.optString("resolution"),
                                    refreshRate = d.optInt("refresh_rate", 0),
                                    online = d.optBoolean("online", false),
                                    allowRemoteControl = d.optBoolean("allow_remote_control", true),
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

    suspend fun fetchPreviewJpeg(session: AuthSession, deviceId: String): ByteArray? =
        withContext(Dispatchers.IO) {
            runCatching {
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/devices/$deviceId/preview")
                    .header("Authorization", "Bearer ${session.token}")
                    .get()
                    .build()
                client.newCall(req).execute().use { resp ->
                    if (resp.code == 200) resp.body?.bytes() else null
                }
            }.getOrNull()
        }

    suspend fun wakeDevice(session: AuthSession, deviceId: String): Result<Unit> =
        withContext(Dispatchers.IO) {
            runCatching {
                val req = Request.Builder()
                    .url("${session.serverUrl}/api/devices/$deviceId/wake")
                    .header("Authorization", "Bearer ${session.token}")
                    .post("{}".toRequestBody(jsonMedia))
                    .build()
                client.newCall(req).execute().use { resp ->
                    if (!resp.isSuccessful) {
                        val text = resp.body?.string().orEmpty()
                        val err = runCatching { JSONObject(text).optString("error") }.getOrDefault("")
                        throw IllegalStateException(
                            when (err) {
                                "device_mac_unavailable" -> "该设备未上报网卡 MAC 地址"
                                "no_online_relay_host" -> "同一局域网下没有在线设备可代发唤醒包"
                                else -> "唤醒失败 (${resp.code})"
                            }
                        )
                    }
                }
            }
        }
}
