//go:build windows

package viewer

import (
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

type winThemePalette struct {
	Dark            bool
	BarBg           uintptr
	Sep             uintptr
	PillBg          uintptr
	PillHover       uintptr
	PillBorder      uintptr
	TrackBg         uintptr
	ActiveBg        uintptr
	ActiveFg        uintptr
	TextMain        uintptr
	TextMuted       uintptr
	Green           uintptr
	GreenBg         uintptr
	GreenHover      uintptr
	GreenBd         uintptr
	RedBg           uintptr
	RedHover        uintptr
	RedBd           uintptr
	RedFg           uintptr
	GrayDot         uintptr
	CapFg           uintptr
	CapHoverBg      uintptr
	CapHoverFg      uintptr
	MenuBg          uintptr
	MenuBorder      uintptr
	MenuHover       uintptr
	MenuDangerFg    uintptr
	MenuDangerBg    uintptr
	ConfirmBg       uintptr
	ConfirmBorder   uintptr
	ConfirmBtnBg    uintptr
	ConfirmBtnHover uintptr
	HudBg           uintptr
	HudBorder       uintptr
	HudText         uintptr
	DwmBorder       uint32
	DwmCaption      uint32
}

const (
	winDwmCornerAttribute = 33         // DWMWA_WINDOW_CORNER_PREFERENCE
	winDwmBorderAttribute = 34         // DWMWA_BORDER_COLOR
	winDwmSuppressBorder  = 0xfffffffe // DWMWA_COLOR_NONE
)

var winViewerTheme atomic.Int32

func applyWinPopupBorder(hwnd uintptr, border uint32) bool {
	if procDwmSetWindowAttribute.Find() != nil {
		return false
	}
	corner := int32(2) // DWMWCP_ROUND
	result, _, _ := procDwmSetWindowAttribute.Call(hwnd, winDwmCornerAttribute, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner))
	if int32(result) < 0 {
		return false
	}
	result, _, _ = procDwmSetWindowAttribute.Call(hwnd, winDwmBorderAttribute, uintptr(unsafe.Pointer(&border)), unsafe.Sizeof(border))
	return int32(result) >= 0
}

func isWinDarkTheme() bool {
	switch viewerTheme(winViewerTheme.Load()) {
	case themeDark:
		return true
	case themeLight:
		return false
	}
	k, err := registry.OpenKey(
		registry.CURRENT_USER,
		`Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`,
		registry.QUERY_VALUE,
	)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		return false
	}
	return val == 0
}

func curWinPalette() winThemePalette {
	if isWinDarkTheme() {
		return winThemePalette{
			Dark:            true,
			BarBg:           rgbColor(24, 24, 27),    // #18181B
			Sep:             rgbColor(39, 39, 42),    // #27272A
			PillBg:          rgbColor(39, 39, 42),    // #27272A
			PillHover:       rgbColor(52, 52, 58),    // #34343A
			PillBorder:      rgbColor(63, 63, 70),    // #3F3F46
			TrackBg:         rgbColor(36, 36, 40),    // #242428
			ActiveBg:        rgbColor(250, 250, 250), // #FAFAFA
			ActiveFg:        rgbColor(9, 9, 11),      // #09090B
			TextMain:        rgbColor(244, 244, 245), // #F4F4F5
			TextMuted:       rgbColor(161, 161, 170), // #A1A1AA
			Green:           rgbColor(16, 185, 129),  // #10B981
			GreenBg:         rgbColor(16, 56, 44),    // emerald dark tint
			GreenHover:      rgbColor(20, 73, 55),
			GreenBd:         rgbColor(20, 120, 88),
			RedBg:           rgbColor(64, 24, 26),
			RedHover:        rgbColor(84, 28, 30),
			RedBd:           rgbColor(153, 45, 45),
			RedFg:           rgbColor(252, 165, 165), // #FCA5A5
			GrayDot:         rgbColor(113, 113, 122), // #71717A
			CapFg:           rgbColor(212, 212, 216), // #D4D4D8
			CapHoverBg:      rgbColor(46, 46, 52),    // #2E2E34
			CapHoverFg:      rgbColor(250, 250, 250), // #FAFAFA
			MenuBg:          rgbColor(24, 24, 27),    // #18181B
			MenuBorder:      rgbColor(39, 39, 42),    // #27272A
			MenuHover:       rgbColor(39, 39, 42),    // #27272A
			MenuDangerFg:    rgbColor(248, 113, 113), // #F87171
			MenuDangerBg:    rgbColor(59, 24, 28),    // #3B181C
			ConfirmBg:       rgbColor(24, 24, 27),    // #18181B
			ConfirmBorder:   rgbColor(63, 63, 70),    // #3F3F46
			ConfirmBtnBg:    rgbColor(39, 39, 42),    // #27272A
			ConfirmBtnHover: rgbColor(52, 52, 58),    // #34343A
			HudBg:           rgbColor(24, 24, 27),    // #18181B
			HudBorder:       rgbColor(63, 63, 70),    // #3F3F46
			HudText:         rgbColor(244, 244, 245), // #F4F4F5
			DwmBorder:       uint32(rgbColor(42, 42, 46)),
			DwmCaption:      uint32(rgbColor(24, 24, 27)),
		}
	}
	return winThemePalette{
		Dark:            false,
		BarBg:           rgbColor(255, 255, 255), // #FFFFFF
		Sep:             rgbColor(228, 228, 231), // #E4E4E7
		PillBg:          rgbColor(255, 255, 255), // #FFFFFF
		PillHover:       rgbColor(244, 244, 245), // #F4F4F5
		PillBorder:      rgbColor(228, 228, 231), // #E4E4E7
		TrackBg:         rgbColor(228, 228, 231), // #E4E4E7
		ActiveBg:        rgbColor(24, 24, 27),    // #18181B
		ActiveFg:        rgbColor(255, 255, 255), // #FFFFFF
		TextMain:        rgbColor(24, 24, 27),    // #18181B
		TextMuted:       rgbColor(113, 113, 122), // #71717A
		Green:           rgbColor(4, 120, 87),    // #047857
		GreenBg:         rgbColor(236, 253, 245), // #ECFDF5
		GreenHover:      rgbColor(209, 250, 229),
		GreenBd:         rgbColor(167, 243, 208), // #A7F3D0
		RedBg:           rgbColor(254, 242, 242), // #FEF2F2
		RedHover:        rgbColor(254, 226, 226), // #FEE2E2
		RedBd:           rgbColor(254, 202, 202), // #FECACA
		RedFg:           rgbColor(220, 38, 38),   // #DC2626
		GrayDot:         rgbColor(161, 161, 170), // #A1A1AA
		CapFg:           rgbColor(82, 82, 91),    // #52525B
		CapHoverBg:      rgbColor(228, 228, 231), // #E4E4E7
		CapHoverFg:      rgbColor(24, 24, 27),    // #18181B
		MenuBg:          rgbColor(255, 255, 255), // #FFFFFF
		MenuBorder:      rgbColor(228, 228, 231), // #E4E4E7
		MenuHover:       rgbColor(244, 244, 245), // #F4F4F5
		MenuDangerFg:    rgbColor(220, 38, 38),   // #DC2626
		MenuDangerBg:    rgbColor(254, 242, 242), // #FEF2F2
		ConfirmBg:       rgbColor(255, 255, 255), // #FFFFFF
		ConfirmBorder:   rgbColor(212, 212, 216), // #D4D4D8
		ConfirmBtnBg:    rgbColor(255, 255, 255), // #FFFFFF
		ConfirmBtnHover: rgbColor(244, 244, 245), // #F4F4F5
		HudBg:           rgbColor(255, 255, 255), // #FFFFFF
		HudBorder:       rgbColor(212, 212, 216), // #D4D4D8
		HudText:         rgbColor(24, 24, 27),    // #18181B
		DwmBorder:       uint32(rgbColor(228, 228, 231)),
		DwmCaption:      uint32(rgbColor(255, 255, 255)),
	}
}
