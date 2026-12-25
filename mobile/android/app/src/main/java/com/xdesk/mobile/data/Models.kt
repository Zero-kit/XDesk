package com.xdesk.mobile.data

data class AuthSession(
    val serverUrl: String,
    val token: String,
    val username: String,
    val isAdmin: Boolean = false,
    val userId: String = "",
)

data class AdminSettings(
    val registrationOpen: Boolean = true,
    val publicHost: String = "",
    val turnPublicPort: String = "",
)

data class DeviceItem(
    val id: String,
    val name: String,
    val os: String,
    val gpu: String,
    val resolution: String,
    val refreshRate: Int,
    val codecs: String = "",
    val version: String = "",
    val notes: String = "",
    val macAddress: String = "",
    val lastSeenAt: Long = 0L,
    val online: Boolean,
    val controllerOnline: Boolean = false,
    val allowRemoteControl: Boolean,
    val cpuPercent: Double?,
    val memPercent: Double?,
    val groupName: String,
) {
    val isOnline: Boolean get() = online || controllerOnline
}

data class AuditLogItem(
    val id: Long,
    val deviceId: String,
    val deviceName: String,
    val sourceDevice: String,
    val action: String,
    val remoteIp: String,
    val detail: String,
    val createdAt: Long,
)

data class SessionItem(
    val id: String,
    val deviceName: String,
    val userAgent: String,
    val createdAt: Long,
    val lastSeenAt: Long,
)

data class HealthInfo(
    val status: String,
    val version: String,
    val rttMs: Long,
    val registrationOpen: Boolean = true,
)

data class StreamPrefs(
    val quality: String = "balanced",     // "eco" | "balanced" | "original"
    val fpsCap: Int = 60,                 // 30 | 60 | 120 | 144
    val codec: String = "auto",           // "auto" | "h265" | "h264"
    val transportMode: String = "auto",   // "auto" | "turn" | "ws-relay"
    val touchMode: String = "trackpad",   // "trackpad" | "direct"
    val chroma444: Boolean = false,
    val audioEnabled: Boolean = true,
    val abrEnabled: Boolean = true,
    val clipboardEnabled: Boolean = true,
    val landscape: Boolean = true,
    val fabOnRight: Boolean = false,
    val fabYRatio: Float = 0.42f,
    val mouseXRatio: Float = 0.15f,
    val mouseYRatio: Float = 0.3f,
)


internal fun canonicalStreamQuality(value: String?): String = when (value) {
    "eco" -> "eco"
    "original" -> "original"
    else -> "balanced"
}
