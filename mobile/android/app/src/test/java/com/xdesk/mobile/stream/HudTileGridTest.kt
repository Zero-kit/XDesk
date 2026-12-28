package com.xdesk.mobile.stream

import androidx.compose.ui.unit.dp
import org.junit.Assert.assertEquals
import org.junit.Test

class HudTileGridTest {
    @Test fun shortcutsFitTheDrawerAfterItsHorizontalPadding() {
        val drawerWidth = 330.dp - 16.dp * 2
        assertEquals(2, HudTileGrid.columns(drawerWidth, 11.dp))
        assertEquals(2, HudTileGrid.columns(drawerWidth, 16.dp))
        assertEquals(1, HudTileGrid.columns(drawerWidth, 22.dp))
    }

    @Test fun wideSheetsKeepOneRowWhenLabelsFit() {
        val sheetWidth = 412.dp - 16.dp * 2
        assertEquals(4, HudTileGrid.columns(sheetWidth, 11.dp))
        assertEquals(2, HudTileGrid.columns(sheetWidth, 14.dp))
    }

    @Test fun keyboardGridKeepsLabelsAndTouchTargetsInsideTheDrawer() {
        val normalWidth = 330.dp - 16.dp * 2
        val narrowWidth = 320.dp * .85f - 48.dp - 16.dp * 2
        assertEquals(4, HudKeyGrid.columns(normalWidth, 12.dp))
        assertEquals(2, HudKeyGrid.columns(normalWidth, 18.dp))
        assertEquals(2, HudKeyGrid.columns(narrowWidth, 9.dp))
        assertEquals(2, HudKeyGrid.columns(narrowWidth, 12.dp))
        assertEquals(1, HudKeyGrid.columns(narrowWidth, 24.dp))
    }
}
