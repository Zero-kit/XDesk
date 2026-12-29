package hostagent

type privacyRect struct {
	Left, Top, Right, Bottom int32
}

// Refresh coverage before destroying obsolete overlays. A failed creation
// leaves every usable overlay in place for the fallback or the next retry.
func reconcilePrivacyCover(existing map[privacyRect]uintptr, desired []privacyRect,
	place func(uintptr, privacyRect) uintptr, closeWindow func(uintptr),
) bool {
	if len(desired) == 0 {
		return false
	}
	wanted := make(map[privacyRect]bool, len(desired))
	complete := true
	for _, rect := range desired {
		if wanted[rect] {
			continue
		}
		wanted[rect] = true
		previous := existing[rect]
		hwnd := place(previous, rect)
		if hwnd == 0 {
			complete = false
			continue
		}
		existing[rect] = hwnd
		if previous != 0 && previous != hwnd {
			closeWindow(previous)
		}
	}
	if complete {
		for rect, hwnd := range existing {
			if !wanted[rect] {
				closeWindow(hwnd)
				delete(existing, rect)
			}
		}
	}
	return complete
}

func privacyCoverBounds(rects []privacyRect) privacyRect {
	if len(rects) == 0 {
		return privacyRect{}
	}
	bounds := rects[0]
	for _, rect := range rects[1:] {
		bounds.Left = min(bounds.Left, rect.Left)
		bounds.Top = min(bounds.Top, rect.Top)
		bounds.Right = max(bounds.Right, rect.Right)
		bounds.Bottom = max(bounds.Bottom, rect.Bottom)
	}
	return bounds
}
