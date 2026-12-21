package hostagent

import "time"

// Native DISPLAYCONFIG_PATH_INFO and DISPLAYCONFIG_MODE_INFO without
// QDC_VIRTUAL_MODE_AWARE. Preserve the original mode union verbatim.
type ccdEndpoint struct {
	Adapter [2]uint32
	ID      uint32
}
type ccdPath struct {
	Source                                                        ccdEndpoint
	SourceMode, SourceStatus                                      uint32
	Target                                                        ccdEndpoint
	TargetMode, Technology, Rotation, Scaling                     uint32
	RateNumerator, RateDenominator, Scan, Available, TargetStatus uint32
	Flags                                                         uint32
}
type ccdMode struct {
	Kind     uint32
	Endpoint ccdEndpoint
	Data     [12]uint32
}

type pathPlan struct {
	active, candidates                          []ccdPath
	reason                                      string
	activeVDD                                   bool
	freeTargets, matchedTargets, matchedSources int
}

// A source can be routed to many targets. Prefer a positively identified
// monitor and validate alternative unused sources for that same monitor.
// Preserve existing paths and move only an identified virtual clone leg.
func extensionPaths(paths []ccdPath, sources, targets map[ccdEndpoint]bool, requireTarget bool) pathPlan {
	var plan pathPlan
	usedSources, usedTargets := map[ccdEndpoint]bool{}, map[ccdEndpoint]bool{}
	activeSources := map[ccdEndpoint]int{}
	for _, p := range paths {
		if p.Flags&1 != 0 {
			activeSources[p.Source]++
		}
	}
	var clonedTarget *ccdEndpoint
	for _, p := range paths {
		if p.Flags&1 == 0 {
			continue
		}
		if p.Available == 0 {
			plan.reason = "active target unavailable"
			return plan
		}
		if targets[p.Target] {
			plan.activeVDD = true
			if clonedTarget != nil {
				plan.reason = "multiple active virtual targets"
				return plan
			}
			if activeSources[p.Source] < 2 {
				plan.reason = "virtual target already has an independent source"
				return plan
			}
			// Replace just the virtual leg of the clone. Keep the physical leg,
			// including its shared source mode, in the supplied configuration.
			target := p.Target
			clonedTarget = &target
			continue
		}
		if !requireTarget && sources[p.Source] {
			plan.reason = "matching source already active, target ownership unknown"
			return plan
		}
		plan.active = append(plan.active, p)
		usedSources[p.Source], usedTargets[p.Target] = true, true
	}
	if len(plan.active) == 0 {
		plan.reason = "no active desktop"
		return plan
	}
	free, matched, sourceMatches := map[ccdEndpoint]bool{}, map[ccdEndpoint]bool{}, map[ccdEndpoint]bool{}
	var preferred, alternate []ccdPath
	for _, p := range paths {
		if p.Available == 0 || usedTargets[p.Target] {
			continue
		}
		free[p.Target] = true
		if clonedTarget != nil && p.Target != *clonedTarget {
			continue
		}
		if sources[p.Source] {
			sourceMatches[p.Source] = true
		}
		if requireTarget && !targets[p.Target] || !requireTarget && !sources[p.Source] {
			continue
		}
		matched[p.Target] = true
		if usedSources[p.Source] {
			continue
		}
		// Let Windows supply the new mode. Inactive mode indices are not valid.
		p.Flags = 1
		p.SourceMode, p.TargetMode = ^uint32(0), ^uint32(0)
		p.Rotation, p.Scaling = 1, 128
		p.RateNumerator, p.RateDenominator, p.Scan = 0, 0, 0
		if sources[p.Source] {
			preferred = append(preferred, p)
		} else {
			alternate = append(alternate, p)
		}
	}
	plan.freeTargets, plan.matchedTargets, plan.matchedSources = len(free), len(matched), len(sourceMatches)
	switch {
	case len(free) == 0:
		plan.reason = "no unused available target"
	case len(matched) == 0:
		plan.reason = "no matching endpoint"
	case len(matched) > 1:
		plan.reason = "ambiguous targets"
	case len(preferred)+len(alternate) == 0:
		plan.reason = "matching target has no free source"
	default:
		plan.candidates = append(preferred, alternate...)
	}
	return plan
}

// System projection can rebuild a simple physical-plus-virtual clone when
// CCD has no independent source. Larger layouts require targeted changes.
func canExtendClone(plan pathPlan, targets, monitors int) bool {
	return plan.activeVDD && plan.reason == "matching target has no free source" &&
		len(plan.active) == 1 && targets == 2 && monitors == 1
}

type vddActivation struct {
	next time.Time
}

func (a *vddActivation) try(now time.Time, activate func() bool) {
	if now.Before(a.next) {
		return
	}
	delay := time.Second
	if activate() {
		delay = 2 * time.Second
	}
	a.next = now.Add(delay)
}
