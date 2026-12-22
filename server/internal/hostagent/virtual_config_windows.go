package hostagent

import (
	"log"
	"strings"
	"syscall"
	"unsafe"
)

var (
	configBufferSizes = user32.NewProc("GetDisplayConfigBufferSizes")
	queryConfig       = user32.NewProc("QueryDisplayConfig")
	applyConfig       = user32.NewProc("SetDisplayConfig")
)

func displaySourceName(source ccdEndpoint) string {
	var info struct {
		Kind, Size uint32
		Source     ccdEndpoint
		Name       [32]uint16
	}
	info.Kind, info.Size, info.Source = 1, uint32(unsafe.Sizeof(info)), source
	status, _, _ := displayDeviceInfo.Call(uintptr(unsafe.Pointer(&info)))
	if status != 0 {
		return ""
	}
	return syscall.UTF16ToString(info.Name[:])
}

func matchesVDDSource(source ccdEndpoint, name, instance string) bool {
	if sourceName := displaySourceName(source); sourceName != "" {
		return strings.EqualFold(sourceName, name)
	}
	// A detached source need not have a GDI name yet.
	return strings.EqualFold(adapterInstanceFromLUID(source.Adapter), instance)
}

// handled means CCD already owns the activation attempt. The GDI fallback
// must not try to attach a detached name for a target routed elsewhere.
func enableVDDPath(name, instance string, triedExtend *bool) (applied, handled bool) {
	const allPaths = 1 // QDC_ALL_PATHS
	var count, n uint32
	status, _, _ := configBufferSizes.Call(allPaths, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&n)))
	if status != 0 || count == 0 || n == 0 {
		log.Printf("[display] GetDisplayConfigBufferSizes status=%d paths=%d modes=%d", status, count, n)
		return false, false
	}
	paths, modes := make([]ccdPath, count), make([]ccdMode, n)
	status, _, _ = queryConfig.Call(allPaths, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&paths[0])), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&modes[0])), 0)
	if status != 0 {
		log.Printf("[display] QueryDisplayConfig status=%d", status)
		return false, false
	}
	monitors, detail := vddMonitors(instance)
	sources, targets := map[ccdEndpoint]bool{}, map[ccdEndpoint]bool{}
	named := 0
	for _, p := range paths[:count] {
		if p.Available == 0 {
			continue
		}
		if _, ok := sources[p.Source]; !ok {
			sources[p.Source] = matchesVDDSource(p.Source, name, instance)
		}
		if _, ok := targets[p.Target]; !ok {
			path := targetMonitor(p.Target)
			if path != "" {
				named++
			}
			targets[p.Target] = monitors[path]
		}
	}
	plan := extensionPaths(paths[:count], sources, targets, len(monitors) > 0)
	if len(plan.candidates) == 0 {
		if !*triedExtend && canExtendClone(plan, len(targets), len(monitors)) {
			*triedExtend = true
			// The user requested an extension. Only fall back to the system
			// projection control when the current layout is a two-target clone.
			const extend, apply = 0x4, 0x80
			code, _, _ := applyConfig.Call(0, 0, 0, 0, extend|apply)
			log.Printf("[display] Windows extend topology %s status=%d", name, code)
			return code == 0, true
		}
		log.Printf("[display] %s: %s (%s monitors=%d paths=%d active=%d availableTargets=%d named=%d unused=%d matchedTargets=%d matchedSources=%d)", name, plan.reason, detail, len(monitors), count, len(plan.active), len(targets), named, plan.freeTargets, plan.matchedTargets, plan.matchedSources)
		return false, plan.activeVDD
	}
	// SDC_USE_SUPPLIED_DISPLAY_CONFIG, no SAVE_TO_DATABASE or ALLOW_CHANGES.
	// Validate only routes to a single identified target, then apply once.
	var last uint32
	for _, candidate := range plan.candidates {
		selected := append(plan.active, candidate)
		set := func(flags uintptr) uint32 {
			r, _, _ := applyConfig.Call(uintptr(len(selected)), uintptr(unsafe.Pointer(&selected[0])), uintptr(n), uintptr(unsafe.Pointer(&modes[0])), 0x20|flags)
			return uint32(r)
		}
		if last = set(0x40); last != 0 {
			continue
		}
		if code := set(0x80); code != 0 {
			log.Printf("[display] SetDisplayConfig apply %s status=%d", name, code)
			return false, plan.activeVDD
		}
		log.Printf("[display] SetDisplayConfig %s source=%+v target=%+v monitorMatch=%t movedClone=%t, awaiting desktop confirmation", name, candidate.Source, candidate.Target, targets[candidate.Target], plan.activeVDD)
		return true, true
	}
	log.Printf("[display] SetDisplayConfig validate %s routes=%d status=%d", name, len(plan.candidates), last)
	return false, plan.activeVDD
}

// Match monitor model names to active GDI sources. A cloned source can have
// several models, so leave its name to the desktop-level fallback.
func windowsMonitorNames() map[string]string {
	const activePaths = 2
	for attempt := 0; attempt < 2; attempt++ {
		var count, n uint32
		if status, _, _ := configBufferSizes.Call(activePaths, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&n))); status != 0 || count == 0 || n == 0 {
			return nil
		}
		paths, modes := make([]ccdPath, count), make([]ccdMode, n)
		status, _, _ := queryConfig.Call(activePaths, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&paths[0])), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&modes[0])), 0)
		if status == 122 {
			continue
		}
		if status != 0 {
			return nil
		}
		names := make(map[string]string)
		for _, path := range paths[:count] {
			key := strings.ToUpper(displaySourceName(path.Source))
			if key == "" {
				continue
			}
			if _, duplicate := names[key]; duplicate {
				names[key] = ""
				continue
			}
			names[key] = ""
			if target, ok := queryTargetDeviceName(path.Target); ok && target.Flags&1 != 0 {
				names[key] = strings.TrimSpace(syscall.UTF16ToString(target.Friendly[:]))
			}
		}
		return names
	}
	return nil
}
