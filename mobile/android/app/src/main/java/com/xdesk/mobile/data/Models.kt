package com.xdesk.mobile.data

data class AuthSession(
    val serverUrl: String,
    val token: String,
    val username: String,
)

data class DeviceItem(
    val id: String,
    val name: String,
    val os: String,
    val gpu: String,
    val resolution: String,
    val refreshRate: Int,
    val online: Boolean,
    val allowRemoteControl: Boolean,
    val cpuPercent: Double?,
    val memPercent: Double?,
    val groupName: String,
)

data class StreamPrefs(
    val quality: String = "balanced",     // "low" | "balanced" | "high"
    val fpsCap: Int = 60,                 // 30 | 60 | 120 | 144
    val codec: String = "auto",           // "auto" | "h265" | "h264"
    val transportMode: String = "auto",   // "auto" | "turn" | "ws-relay"
    val touchMode: String = "trackpad",   // "trackpad" | "direct"
    val audioEnabled: Boolean = true,
    val abrEnabled: Boolean = true,
    val clipboardEnabled: Boolean = true,
)
