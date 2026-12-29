package com.xdesk.mobile.data

import com.xdesk.mobile.stream.VIDEO_LIMITS_KBPS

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
    val privacyActive: Boolean,
    val cpuPercent: Double?,
    val memPercent: Double?,
    val groupName: String,
) {
    val isOnline: Boolean get() = online || controllerOnline

    // A status event can precede the next list response, or arrive while it is
    // in flight. Apply privacy immediately without changing remote access.
    internal fun withPendingPrivacy(blocked: Set<String>): DeviceItem =
        if (!privacyActive && id in blocked) copy(privacyActive = true) else this
}

data class AuditLogPage(val logs: List<AuditLogItem>, val more: Boolean)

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
    val buildSha256: String? = null,
    val schemaVersion: Int? = null,
)

data class StreamPrefs(
    val quality: String = "balanced",     // "eco" | "balanced" | "original"
    val fpsCap: Int = 60,                 // 30 | 60 | 120 | 144
    val codec: String = "auto",           // "auto" | "av1" | "h265" | "h264"
    val hdr10: Boolean = false,          // local display and decoder preference
    val transportMode: String = "auto",   // "auto" | "turn" | "ws-relay"
    val touchMode: String = "trackpad",   // "trackpad" | "direct"
    val smartMouseMode: String = "auto",
    val chroma444: Boolean = false,
    val audioEnabled: Boolean = true,
    val abrEnabled: Boolean = true,
    val videoLimitKbps: Int = 0,
    val clipboardEnabled: Boolean = true,
    val landscape: Boolean = true,
    val fabOnRight: Boolean = false,
    val fabYRatio: Float = 0.42f,
    val mouseXRatio: Float = 0.15f,
    val mouseYRatio: Float = 0.3f,
)

internal fun canonicalVideoLimitKbps(value: Int): Int = value.takeIf { it in VIDEO_LIMITS_KBPS } ?: 0

internal fun canonicalStreamQuality(value: String?): String = when (value) {
    "eco" -> "eco"
    "original" -> "original"
    else -> "balanced"
}
