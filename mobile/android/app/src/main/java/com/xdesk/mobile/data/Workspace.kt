package com.xdesk.mobile.data

import com.xdesk.core.mobilecore.Mobilecore
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.withTimeout
import okhttp3.*
import okio.ByteString
import okio.ByteString.Companion.toByteString
import java.util.UUID

// One short-lived, video-free request. Never replay a launch on reconnect.
internal suspend fun OkHttpClient.workspaceRequest(
    auth: AuthSession, device: String, endpointKey: String, appId: String? = null,
): JsonObject = withTimeout(15000L) {
    val base = auth.serverUrl.trimEnd('/').replaceFirst("https://", "wss://").replaceFirst("http://", "ws://")
    val sid = "hl_" + UUID.randomUUID().toString()
    val cipher = Mobilecore.newWorkspaceRelay(sid, endpointKey)
    val events = Channel<JsonObject>(16)
    fun emit(packet: JsonObject) {
        if (!events.trySend(packet).isSuccess) events.close()
    }
    open class SocketListener : WebSocketListener() {
        fun refuse() = events.close(IllegalStateException(msgText(R.string.connection_refused)))
        override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { events.close(t) }
        override fun onClosing(webSocket: WebSocket, code: Int, reason: String) { events.close() }
        override fun onMessage(webSocket: WebSocket, text: String) { refuse() }
        override fun onMessage(webSocket: WebSocket, bytes: ByteString) { refuse() }
    }
    val signalListener = object : SocketListener() {
        private var ready = false

        override fun onMessage(webSocket: WebSocket, text: String) {
            val packet = runCatching { parseApiObject(text) }.getOrNull()
            if (!ready) {
                if (packet == null || !isSignalingGreeting(packet.text("type"), packet.text("to"))) {
                    refuse()
                    return
                }
                ready = true
                emit(packet)
            } else if (packet != null && packet.string("type") == "rtc.error") {
                emit(packet)
            }
        }
    }
    val relayListener = object : SocketListener() {
        private var verified = false

        override fun onOpen(webSocket: WebSocket, response: Response) {
            if (runCatching { webSocket.send(cipher.hello().toByteString()) }.getOrDefault(false)) {
                emit(buildJsonObject { put("type", "relay.open") })
            } else refuse()
        }
        override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
            val plain = try {
                if (!verified) {
                    val reply = cipher.handshake(bytes.toByteArray())
                    if (reply == null || reply.isEmpty()) verified = true
                    else check(webSocket.send(reply.toByteString()))
                    return
                }
                cipher.open(bytes.toByteArray())
            } catch (_: Exception) {
                refuse()
                return
            }
            if (plain.size < 2 || plain[0].toInt() != 3) return
            val packet = runCatching { parseApiObject(plain.decodeToString(1)) }.getOrNull() ?: return
            if ("message_code" in packet) {
                val code = packet.string("message_code")
                emit(buildJsonObject {
                    packet.forEach { (key, value) -> put(key, value) }
                    put("message", Mobilecore.controlMessage(code, packet.string("message_args"), code))
                })
            } else emit(packet)
        }
    }
    fun socket(path: String, listener: WebSocketListener) = newWebSocket(Request.Builder().url(base + path)
        .header("Authorization", "Bearer " + auth.token).build(), listener)
    fun signal(type: String, workspace: Boolean = false) = buildJsonObject {
        put("type", type)
        put("session_id", sid)
        put("to", device)
        if (workspace) put("payload", buildJsonObject { put("mode", "workspace") })
    }
    suspend fun awaitPacket(type: String): JsonObject {
        for (packet in events) {
            when (packet.string("type")) {
                type -> return packet
                "rtc.error", "session.denied" -> error(msgText(R.string.connection_refused))
            }
        }
        error(msgText(R.string.connection_closed))
    }
    val signalSocket = socket(CONTROLLER_PATH, signalListener)
    var relay: WebSocket? = null
    try {
        awaitPacket("ws.ready")
        relay = socket("/ws/relay?role=controller&session_id=$sid", relayListener)
        awaitPacket("relay.open")
        check(signalSocket.send(signal("relay.request", workspace = true).toString()))
        check(awaitPacket("session.ready").string("mode") == "workspace")
        val request = buildJsonObject {
            put("type", if (appId == null) "workspace.list" else "app.start")
            if (appId != null) put("id", appId)
        }
        check(relay.send(cipher.seal(byteArrayOf(3) + request.toString().toByteArray()).toByteString()))
        awaitPacket(if (appId == null) "workspace.list" else "app.result")
    } finally {
        events.close()
        if (relay != null) signalSocket.send(signal("rtc.hangup").toString())
        relay?.close(1000, null)
        signalSocket.close(1000, null)
    }
}
