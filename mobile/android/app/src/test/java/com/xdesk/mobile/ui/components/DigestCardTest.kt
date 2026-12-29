package com.xdesk.mobile.ui.components

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class DigestCardTest {
    @Test fun digestCardsRequireExactlyOneFullHexDigest() {
        val hash = "f1".repeat(32)
        assertEquals(hash, validSha256(hash))
        for (value in listOf(null, "", hash.drop(1), "$hash\n", "sha256:$hash", "x".repeat(64))) {
            assertNull(validSha256(value))
        }
    }

    @Test fun wrappingPreservesEveryDigitAndTheOriginalCase() {
        val hash = "0123456789aBcDeF".repeat(4)
        for (columns in listOf(1, 2, 4)) {
            val lines = digestLines(hash, columns).lines()
            assertEquals(8 / columns, lines.size)
            lines.forEach { assertEquals(columns * 9 - 1, it.length) }
            assertEquals(hash.chunked(8), lines.flatMap { it.split(' ') })
            assertEquals(hash, validSha256(hash))
        }
    }
}
