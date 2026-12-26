package com.xdesk.mobile.share

/** One encoder per projection. Viewer preferences must not restart it. */
internal enum class ShareVideoProfile(
    val quality: String, val maxEdge: Int, val fps: Int,
    private val avcKbps: Int, private val efficientKbps: Int,
) {
    Saver("eco", 960, 24, 2000, 1500),
    Balanced("balanced", 1280, 30, 4000, 3000),
    High("original", 1920, 60, 8000, 6000);

    fun bitrateKbps(codec: String) = if (codec == "h264") avcKbps else efficientKbps

    fun encodedSize(width: Int, height: Int): Pair<Int, Int> {
        val scale = minOf(1.0, maxEdge.toDouble() / maxOf(width, height, 1))
        fun aligned(value: Int) = ((value * scale).toInt() / 16).coerceAtLeast(1) * 16
        return aligned(width) to aligned(height)
    }

    companion object {
        fun resolve(quality: String?) = entries.firstOrNull { it.quality == quality } ?: Balanced
    }
}
