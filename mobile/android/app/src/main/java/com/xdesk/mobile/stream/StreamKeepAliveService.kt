package com.xdesk.mobile.stream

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

/**
 * Lightweight foreground service keeping the remote streaming socket alive when
 * the user briefly switches to another app (e.g. replying to a message).
 */
class StreamKeepAliveService : Service() {
    companion object {
        private const val CHANNEL_ID = "xdesk_stream_keepalive"
        private const val NOTIF_ID = 1001
        private const val EXTRA_DEVICE = "device_name"

        fun start(context: Context, deviceName: String) {
            val intent = Intent(context, StreamKeepAliveService::class.java).apply {
                putExtra(EXTRA_DEVICE, deviceName)
            }
            runCatching {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                    context.startForegroundService(intent)
                } else {
                    context.startService(intent)
                }
            }
        }

        fun stop(context: Context) {
            runCatching {
                context.stopService(Intent(context, StreamKeepAliveService::class.java))
            }
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val deviceName = intent?.getStringExtra(EXTRA_DEVICE).orEmpty().ifBlank { "远端电脑" }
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

        val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Notification.Builder(this, CHANNEL_ID)
        } else {
            @Suppress("DEPRECATION")
            Notification.Builder(this)
        }
        val notif = builder
            .setContentTitle("XDesk 正在远程连接")
            .setContentText("已连接 $deviceName · 点击返回远程桌面")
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
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val nm = getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager ?: return
            val ch = NotificationChannel(
                CHANNEL_ID,
                "远程连接保活",
                NotificationManager.IMPORTANCE_LOW,
            ).apply {
                description = "切换后台时保持远程桌面连接不断开"
                setShowBadge(false)
            }
            nm.createNotificationChannel(ch)
        }
    }
}
