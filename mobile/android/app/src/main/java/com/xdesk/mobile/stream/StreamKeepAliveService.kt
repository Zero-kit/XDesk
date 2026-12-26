package com.xdesk.mobile.stream

import com.xdesk.mobile.msgText
import com.xdesk.mobile.R
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.asSharedFlow

/**
 * Lightweight foreground service keeping the remote streaming socket alive when
 * the user briefly switches to another app (e.g. replying to a message).
 */
class StreamKeepAliveService : Service() {
    companion object {
        private const val CHANNEL_ID = "xdesk_stream_keepalive"
        private const val NOTIF_ID = 1001
        private const val EXTRA_DEVICE = "device_name"
        private val timeoutEvents = MutableSharedFlow<Unit>(extraBufferCapacity = 1)
        internal val timeouts = timeoutEvents.asSharedFlow()

        fun start(context: Context, deviceName: String) {
            val intent = Intent(context, StreamKeepAliveService::class.java).apply {
                putExtra(EXTRA_DEVICE, deviceName)
            }
            runCatching {
                context.startForegroundService(intent)
            }
        }

        fun stop(context: Context) {
            runCatching {
                context.stopService(Intent(context, StreamKeepAliveService::class.java))
            }
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onTimeout(startId: Int, fgsType: Int) {
        // Android 15+ gives dataSync services only a few seconds to stop.
        stopSelf()
        timeoutEvents.tryEmit(Unit)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val deviceName = intent?.getStringExtra(EXTRA_DEVICE).orEmpty().ifBlank { msgText(R.string.remote_computer) }
        ensureChannel()

        val openIntent = Intent(this, StreamActivity::class.java).apply {
            addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
        }
        val pi = PendingIntent.getActivity(
            this,
            0,
            openIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )

        val builder = Notification.Builder(this, CHANNEL_ID)
        val notif = builder
            .setContentTitle(msgText(R.string.xdesk_remote_session))
            .setContentText(msgText(R.string.return_to_desktop, deviceName))
            .setSmallIcon(android.R.drawable.stat_sys_data_bluetooth)
            .setOngoing(true)
            .setContentIntent(pi)
            .build()

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(NOTIF_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        } else {
            startForeground(NOTIF_ID, notif)
        }
        return START_NOT_STICKY
    }

    private fun ensureChannel() {
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager ?: return
        val ch = NotificationChannel(
            CHANNEL_ID,
            msgText(R.string.keep_remote_sessions_active),
            NotificationManager.IMPORTANCE_LOW,
        ).apply {
            description = msgText(R.string.background_connection_help)
            setShowBadge(false)
        }
        nm.createNotificationChannel(ch)
    }
}
