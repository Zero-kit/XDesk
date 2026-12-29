package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/mod/semver"
	"xdesk/server/internal/auth"
	"xdesk/server/internal/store"
)

// This is the first distinct build requiring same-account authorization.
// A version alone cannot prove the host is enrolled or able to reconnect.
const (
	firstAccountHost = "v0.6.4-dev.3"
	// A new patch must explicitly revise its supported migration window.
	// Never infer the rules of a future release from its version number.
	lastAccountTarget = "v0.6.4"
)

type upgradeHost struct {
	store.UpgradeDevice
	Online *bool  `json:"online"`
	Status string `json:"status"`
	Action string `json:"action"`
}

type upgradeReport struct {
	Target   string        `json:"target"`
	Schema   int           `json:"schema"`
	Minimum  string        `json:"minimum_host"`
	Maximum  string        `json:"maximum_target"`
	InWindow bool          `json:"target_in_window"`
	Hosts    []upgradeHost `json:"hosts"`
	Disabled int           `json:"disabled"`
	AtRisk   int           `json:"at_risk"`
}

func checkHostUpgrade(target string, schema int, devices []store.UpgradeDevice, presence func(string, string) (bool, bool)) upgradeReport {
	report := upgradeReport{
		Target: target, Schema: schema, Minimum: firstAccountHost, Maximum: lastAccountTarget, Hosts: []upgradeHost{},
		InWindow: store.ValidUpdateTag(target) && semver.Canonical(target) == target &&
			semver.Compare(target, firstAccountHost) >= 0 && semver.Compare(target, lastAccountTarget) <= 0,
	}
	for _, d := range devices {
		if !d.Allowed {
			report.Disabled++
			continue
		}
		h := upgradeHost{UpgradeDevice: d}
		if presence != nil {
			online, _ := presence(d.UserID, d.ID)
			h.Online = &online
		}
		v := "v" + strings.TrimPrefix(strings.TrimSpace(d.Version), "v")
		switch {
		case !store.ValidUpdateTag(v) || semver.Canonical(v) != v:
			h.Status = "unknown_version"
		case semver.Compare(v, firstAccountHost) < 0:
			h.Status = "legacy"
		case !d.HasGrant:
			h.Status = "approval_required"
		case !report.InWindow || semver.Compare(v, target) > 0:
			h.Status = "outside_window"
		case h.Online == nil:
			h.Status = "unverified"
		case !*h.Online:
			h.Status = "offline"
		default:
			// Presence on this server requires both a valid device credential
			// and account_access=1. This does not predict future protocols.
			h.Status = "account_access_seen"
		}
		switch {
		case !d.HasGrant || h.Status == "legacy":
			h.Action = "local_required"
		case h.Status != "account_access_seen":
			h.Action = "review"
		case v == target:
			h.Action = "current"
		default:
			h.Action = "candidate"
		}
		if h.Action == "local_required" || h.Action == "review" {
			report.AtRisk++
		}
		report.Hosts = append(report.Hosts, h)
	}
	return report
}

func (s *Server) handleUpgradeCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	claims, _ := auth.FromContext(r.Context())
	if !claims.IsAdmin {
		writeErr(w, 403, "admin_required")
		return
	}
	target := r.URL.Query().Get("target")
	if !store.ValidUpdateTag(target) || semver.Canonical(target) != target || semver.Compare(target, firstAccountHost) < 0 {
		writeErr(w, 400, "invalid_update_policy")
		return
	}
	schema, devices, err := s.store.UpgradeInventory(r.Context())
	if err != nil {
		writeErr(w, 500, "db_error")
		return
	}
	writeJSON(w, 200, checkHostUpgrade(target, schema, devices, s.hub.HostPresence))
}

// A target binary can inspect a pre-migration snapshot without starting a
// server. Absent live presence is never represented as a successful check.
func inspectUpgrade(args []string, out, errOut io.Writer) int {
	if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
		fmt.Fprintln(errOut, "usage: xdesk-server --check-upgrade PATH_TO_XDESK_DB")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	schema, devices, err := store.ReadUpgradeInventory(ctx, args[1])
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	report := checkHostUpgrade("v"+Version, schema, devices, nil)
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	if !report.InWindow || report.AtRisk > 0 {
		return 2
	}
	return 0
}
