package com.xdesk.mobile.data

import okhttp3.ResponseBody

// Match the server's JPEG limit, including responses without a Content-Length.
private const val maxBytes = 256L * 1024

internal fun ResponseBody.readPreviewBytes(): ByteArray? {
    if (contentLength() == 0L || contentLength() > maxBytes) return null
    val source = source()
    if (source.request(maxBytes + 1)) return null
    return source.readByteArray().takeIf { it.isNotEmpty() }
}

// The host usually sends 480px thumbnails. Bound the decoded size as well as
// the wire size so a highly compressed image cannot exhaust the bitmap heap.
internal fun previewSampleSize(width: Int, height: Int): Int {
    if (width <= 0 || height <= 0) return 0
    var sample = 1
    while (maxOf(width, height) > 1024L * sample) sample *= 2
    return sample
}
