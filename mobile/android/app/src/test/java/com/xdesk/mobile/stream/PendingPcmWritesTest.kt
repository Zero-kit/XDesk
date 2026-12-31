package com.xdesk.mobile.stream

import org.junit.Assert.assertEquals
import org.junit.Test

class PendingPcmWritesTest {
    @Test
    fun retriesOnlyTheUnwrittenTailBeforeNextPacket() {
        val packets = PendingPcmWrites()
        val calls = mutableListOf<Triple<Byte, Int, Int>>()
        val write: (ByteArray, Int, Int) -> Int = { data, offset, count ->
            calls += Triple(data.first(), offset, count)
            if (calls.size == 1) 4 else count
        }
        packets.offer(ByteArray(12) { 1 }, write)
        packets.offer(ByteArray(8) { 2 }, write)
        assertEquals(listOf(Triple(1.toByte(), 0, 12), Triple(1.toByte(), 4, 8), Triple(2.toByte(), 0, 8)), calls)
        assertEquals(1L, packets.shortWrites)
        assertEquals(0L, packets.droppedBytes)
    }

    @Test
    fun aStalledTailCannotGrowBetweenPackets() {
        val packets = PendingPcmWrites()
        repeat(3) { packets.offer(ByteArray(8)) { _, _, _ -> 0 } }
        assertEquals(5L, packets.zeroWrites)
        assertEquals(16L, packets.droppedBytes)
        packets.clear()
        var calls = 0
        packets.offer(ByteArray(8)) { _, _, count -> calls++; count }
        assertEquals(1, calls)
    }
}
