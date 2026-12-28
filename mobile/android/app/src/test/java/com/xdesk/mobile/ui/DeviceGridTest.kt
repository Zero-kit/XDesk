package com.xdesk.mobile.ui

import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import org.junit.Assert.assertEquals
import org.junit.Test

class DeviceGridTest {
    @Test fun cardsFitPhonesLandscapeAndTabletsWithoutOverrunningThePage() {
        for (scale in listOf(1f, 2.625f, 3f)) with(Density(scale)) {
            for ((width, columns) in listOf(320 to 1, 412 to 1, 600 to 2, 800 to 2, 1024 to 3, 1280 to 4)) {
                val available = width.dp.roundToPx() - 2 * DeviceGrid.pagePadding.roundToPx()
                val spacing = DeviceGrid.spacing.roundToPx()
                val sizes = with(DeviceGrid.columns) { calculateCrossAxisCellSizes(available, spacing) }
                assertEquals("Width $width dp at density $scale", columns, sizes.size)
                assertEquals(available, sizes.sum() + spacing * (columns - 1))
            }
        }
    }
}
