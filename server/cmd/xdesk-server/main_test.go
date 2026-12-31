package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"

	"github.com/pion/turn/v4"

	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xdesk/server/internal/relay"
	"xdesk/server/internal/signaling"
	"xdesk/server/internal/store"
	"xdesk/server/internal/stream"
)

func setupTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	srv := newTestServer(t)
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return srv, ts
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open sqlite memory db: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	return NewServer(Config{
		SetupDigest: testSetupDigest(),
		JWTSecret:   "test-secret-123",
		TURNPort:    "3478",
		TURNUser:    "xdesk",
		TURNPass:    "xdesk_turn_pass",
	}, st)
}

func TestEmbeddedTURNUsesOnePersistedSecret(t *testing.T) {
	srv := newTestServer(t)
	start := make(chan struct{})
	const callers = 8
	results := make(chan string, callers)
	for range callers {
		go func() {
			<-start
			_, secret := srv.embeddedTURNCredentials()
			results <- secret
		}()
	}
	close(start)
	first := <-results
	if first == "" {
		t.Error("missing TURN secret")
	}
	for range callers - 1 {
		if <-results != first {
			t.Error("concurrent callers received different TURN secrets")
		}
	}
	if secret, err := srv.store.GetSetting("embedded_turn_secret", ""); err != nil || secret != first {
		t.Fatal("TURN secret did not persist")
	}
}

func doJSON(t *testing.T, method, url, token string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, url, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAuthDevicesAndSignalingRelay(t *testing.T) {
	srv, ts := setupTestServer(t)

	// 1. Public health check should not leak TURN credentials
	code, health := doJSON(t, "GET", ts.URL+"/api/health", "", nil)
	if code != 200 || health["status"] != "ok" {
		t.Fatalf("unexpected health response: %d %v", code, health)
	}
	if health["schema_version"] != float64(store.SchemaVersion()) || health["version"] != Version ||
		health["revision"] != sourceRevision() || health["build_sha256"] != buildDigest() || len(buildDigest()) != 64 {
		t.Fatalf("missing server build information: %v", health)
	}
	if _, leaked := health["ice_servers"]; leaked {
		t.Fatalf("expected /api/health not to expose ice_servers publicly")
	}

	// 2. Register first user (becomes admin)
	code, reg := doJSON(t, "POST", ts.URL+"/api/auth/register", "", map[string]any{"setup_token": testSetupToken,
		"username":    "admin",
		"password":    "password123-fixture",
		"device_name": "Control-Mac",
		"client_info": "OtherHost · macOS (arm64)",
	})
	if code != 200 {
		t.Fatalf("register failed: %d %v", code, reg)
	}
	token, _ := reg["token"].(string)
	user := reg["user"].(map[string]any)
	if user["is_admin"] != true {
		t.Fatalf("expected first user to be admin, got %v", user)
	}

	// Authenticated /api/ice returns auto-derived STUN/TURN with embedded secret
	code, iceRes := doJSON(t, "GET", ts.URL+"/api/ice", token, nil)
	if code != 200 {
		t.Fatalf("get /api/ice failed: %d", code)
	}
	autoICE := iceRes["ice_servers"].([]any)
	if len(autoICE) != 2 || !strings.HasPrefix(autoICE[0].(map[string]any)["urls"].(string), "stun:") || !strings.HasPrefix(autoICE[1].(map[string]any)["urls"].(string), "turn:") {
		t.Fatalf("expected auto-derived stun/turn in /api/ice, got %v", autoICE)
	}

	// Verify X-Forwarded-Host drives auto-derived STUN/TURN host
	reqXFH, _ := http.NewRequest("GET", ts.URL+"/api/ice", nil)
	reqXFH.Header.Set("Authorization", "Bearer "+token)
	reqXFH.Header.Set("X-Forwarded-Host", "203.0.113.10:8080")
	respXFH, err := http.DefaultClient.Do(reqXFH)
	if err != nil {
		t.Fatalf("get /api/ice with X-Forwarded-Host failed: %v", err)
	}
	var xfhBody map[string]any
	_ = json.NewDecoder(respXFH.Body).Decode(&xfhBody)
	respXFH.Body.Close()
	xfhICE := xfhBody["ice_servers"].([]any)
	if xfhICE[0].(map[string]any)["urls"] != "stun:203.0.113.10:3478" || xfhICE[1].(map[string]any)["urls"] != "turn:203.0.113.10:3478" {
		t.Fatalf("expected X-Forwarded-Host stun/turn 203.0.113.10:3478, got %v", xfhICE)
	}

	// Verify /api/admin/settings exposes effective_stun_url and effective_turn_url
	code, initAdm := doJSON(t, "GET", ts.URL+"/api/admin/settings", token, nil)
	if code != 200 || initAdm["effective_stun_url"] == "" || initAdm["effective_turn_url"] == "" {
		t.Fatalf("expected effective_stun_url/effective_turn_url in admin settings, got %d %v", code, initAdm)
	}

	// 3. Register host device
	code, devRes := doJSON(t, "POST", ts.URL+"/api/devices/register", token, map[string]any{
		"id":           "dev_win4080",
		"name":         "WIN-GAMING-4080",
		"os":           "windows",
		"gpu":          "RTX 4080 NVENC",
		"resolution":   "2560x1440",
		"refresh_rate": 144,
		"codecs":       "H.265,AV1,H.264",
	})
	if code != 200 {
		t.Fatalf("device register failed: %d %v", code, devRes)
	}

	// 4. Connect host & controller WebSockets and verify relay
	wsHdr := http.Header{"Authorization": {"Bearer " + token}}
	hostToken := fixtureHostCredential(t, ts.URL, token, "dev_win4080")
	hostWS, _, err := websocket.DefaultDialer.Dial(stream.HostSignalURL(ts.URL, "dev_win4080"), http.Header{"Authorization": {"Bearer " + hostToken}})
	if err != nil {
		t.Fatalf("host ws dial: %v", err)
	}
	defer hostWS.Close()

	ctrlWS, _, err := websocket.DefaultDialer.Dial(stream.ControllerSignalURL(ts.URL), wsHdr)
	if err != nil {
		t.Fatalf("controller ws dial: %v", err)
	}
	defer ctrlWS.Close()

	// Drain welcome messages
	var m signaling.Message
	_ = hostWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := hostWS.ReadJSON(&m); err != nil || m.Type != "ws.ready" || m.To == "" {
		t.Fatalf("expected host ws.ready, got %v %v", m, err)
	}
	_ = ctrlWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	if err := ctrlWS.ReadJSON(&m); err != nil || m.Type != "ws.ready" || m.To == "" {
		t.Fatalf("expected controller ws.ready, got %v %v", m, err)
	}

	// Connect the terminal relay before the host reports audit events.
	request := signaling.Message{
		Type: "relay.request", To: "dev_win4080", SessionID: "hl_test",
		Payload: json.RawMessage(`{"mode":"terminal"}`),
	}
	if err := ctrlWS.WriteJSON(request); err != nil {
		t.Fatal(err)
	}
	if err := hostWS.ReadJSON(&m); err != nil || m.Type != "relay.request" || m.SessionID != "hl_test" {
		t.Fatalf("expected terminal relay request, got %v %v", m, err)
	}

	// Only allowlisted host-side audit events should reach the account log.
	for _, event := range []string{"unknown", "terminal.open", "terminal.close"} {
		raw, _ := json.Marshal(event)
		if err := hostWS.WriteJSON(signaling.Message{Type: "tool.audit", SessionID: "hl_test", Payload: raw}); err != nil {
			t.Fatal(err)
		}
	}
	if err := hostWS.WriteJSON(signaling.Message{Type: "ping"}); err != nil {
		t.Fatal(err)
	}
	var pong signaling.Message
	if err := hostWS.ReadJSON(&pong); err != nil || pong.Type != "pong" {
		t.Fatalf("audit sync: %v %s", err, pong.Type)
	}
	code, audit := doJSON(t, "GET", ts.URL+"/api/audit-logs", token, nil)
	if code != 200 {
		t.Fatal("audit logs", code)
	}
	var expectedSource string
	for _, v := range audit["logs"].([]any) {
		entry := v.(map[string]any)
		if entry["action"] == "session.connect" {
			expectedSource, _ = entry["source_device"].(string)
		}
	}
	if expectedSource != "Control-Mac" {
		t.Fatalf("expected the controller hostname, got %q", expectedSource)
	}
	tools := 0
	for _, v := range audit["logs"].([]any) {
		entry := v.(map[string]any)
		if entry["action"] == "session.tool" {
			if entry["device_id"] != "dev_win4080" || entry["device_name"] != "WIN-GAMING-4080" ||
				entry["source_device"] != expectedSource {
				t.Fatalf("unexpected tool audit direction: %v", entry)
			}
			tools++
		}
	}
	if tools != 2 {
		t.Fatalf("expected two tool audit events, got %d", tools)
	}

	for _, sessionID := range []string{"hl_stale", "hl_test"} {
		if err := ctrlWS.WriteJSON(signaling.Message{
			Type: "rtc.hangup", To: "dev_win4080", SessionID: sessionID,
		}); err != nil {
			t.Fatal(err)
		}
		if err := hostWS.ReadJSON(&m); err != nil || m.SessionID != sessionID {
			t.Fatalf("expected relayed hangup %s, got %v %v", sessionID, m, err)
		}
		_, audit = doJSON(t, "GET", ts.URL+"/api/audit-logs", token, nil)
		disconnects := 0
		for _, v := range audit["logs"].([]any) {
			entry := v.(map[string]any)
			if entry["action"] == "session.disconnect" {
				disconnects++
				if entry["source_device"] != "Control-Mac" || entry["device_name"] != "WIN-GAMING-4080" {
					t.Fatalf("unexpected disconnect direction: %v", entry)
				}
			}
		}
		if (sessionID == "hl_stale" && disconnects != 0) || (sessionID == "hl_test" && disconnects != 1) {
			t.Fatalf("session %s produced %d disconnect audits", sessionID, disconnects)
		}
	}

	fileRequest := signaling.Message{
		Type: "relay.request", To: "dev_win4080", SessionID: "hl_files",
		Payload: json.RawMessage(`{"mode":"files"}`),
	}
	if err := ctrlWS.WriteJSON(fileRequest); err != nil {
		t.Fatal(err)
	}
	if err := hostWS.ReadJSON(&m); err != nil || m.SessionID != fileRequest.SessionID {
		t.Fatalf("expected file manager relay, got %v %v", m, err)
	}
	fileEvents := map[string]string{
		"files.active":        "已切换到文件管理",
		"files.upload.ok":     "文件上传已保存到被控端",
		"files.download.ok":   "被控端已发送全部文件数据",
		"files.delete.ok":     "文件删除操作成功",
		"files.rename.failed": "文件重命名失败",
	}
	for event := range fileEvents {
		raw, _ := json.Marshal(event)
		if err := hostWS.WriteJSON(signaling.Message{Type: "tool.audit", SessionID: fileRequest.SessionID, Payload: raw}); err != nil {
			t.Fatal(err)
		}
	}
	if err := hostWS.WriteJSON(signaling.Message{Type: "ping"}); err != nil {
		t.Fatal(err)
	}
	if err := hostWS.ReadJSON(&pong); err != nil || pong.Type != "pong" {
		t.Fatalf("file audit sync: %v %s", err, pong.Type)
	}
	code, audit = doJSON(t, "GET", ts.URL+"/api/audit-logs", token, nil)
	if code != 200 {
		t.Fatal("file audit logs", code)
	}
	seenFileDetails := map[string]bool{}
	for _, v := range audit["logs"].([]any) {
		entry := v.(map[string]any)
		if entry["action"] == "session.tool" && entry["source_device"] == "Control-Mac" &&
			entry["device_name"] == "WIN-GAMING-4080" {
			detail, _ := entry["detail"].(string)
			seenFileDetails[detail] = true
		}
	}
	for _, detail := range fileEvents {
		if !seenFileDetails[detail] {
			t.Fatalf("missing file audit with controller → host direction: %s", detail)
		}
	}

	// Verify device list shows online = true
	code, listRes := doJSON(t, "GET", ts.URL+"/api/devices", token, nil)
	if code != 200 {
		t.Fatalf("list devices failed: %d", code)
	}
	devs := listRes["devices"].([]any)
	if len(devs) != 1 || devs[0].(map[string]any)["online"] != true {
		t.Fatalf("expected 1 online device, got %v", devs)
	}

	// Controller sends rtc.offer -> Host receives it
	offer := signaling.Message{
		Type:      "rtc.offer",
		To:        "dev_win4080",
		SessionID: "rtc_1",
		Payload:   json.RawMessage(`{"sdp":"dummy","type":"offer"}`),
	}
	if err := ctrlWS.WriteJSON(offer); err != nil {
		t.Fatal(err)
	}
	_ = hostWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	var relayed signaling.Message
	if err := hostWS.ReadJSON(&relayed); err != nil {
		t.Fatalf("host read relayed offer: %v", err)
	}
	if relayed.Type != "rtc.offer" || relayed.SessionID != "rtc_1" || relayed.From == "" {
		t.Fatalf("unexpected relayed offer: %+v", relayed)
	}

	// Disable allow_remote_control on host -> offer should be blocked with rtc.error
	code, _ = doJSON(t, "PATCH", ts.URL+"/api/devices/dev_win4080", token, map[string]any{
		"allow_remote_control": false,
	})
	if code != 200 {
		t.Fatalf("patch device failed: %d", code)
	}

	if err := ctrlWS.WriteJSON(offer); err != nil {
		t.Fatal(err)
	}
	_ = ctrlWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		var msg signaling.Message
		if err := ctrlWS.ReadJSON(&msg); err != nil {
			t.Fatalf("expected rtc.error, read err: %v", err)
		}
		if msg.Type == "rtc.error" {
			if msg.Error != "host_remote_control_disabled" {
				t.Fatalf("unexpected rtc.error: %+v", msg)
			}
			break
		}
	}

	// 5. Admin STUN/TURN settings reflected in /api/health
	code, adm := doJSON(t, "PATCH", ts.URL+"/api/admin/settings", token, map[string]any{
		"registration_open": false,
		"stun_url":          "stun:custom.example.com:3478",
		"turn_url":          "turn:custom.example.com:3478",
		"turn_user":         "xuser",
		"turn_pass":         "xpass",
	})
	if code != 200 || adm["turn_url"] != "turn:custom.example.com:3478" {
		t.Fatalf("patch admin settings failed: %d %v", code, adm)
	}
	code, health2 := doJSON(t, "GET", ts.URL+"/api/health", "", nil)
	if code != 200 || health2["registration_open"] != false {
		t.Fatalf("expected registration_open false in health: %v", health2)
	}
	code, iceRes2 := doJSON(t, "GET", ts.URL+"/api/ice", token, nil)
	if code != 200 {
		t.Fatalf("get /api/ice after override failed: %d", code)
	}
	ice := iceRes2["ice_servers"].([]any)
	if len(ice) != 2 || ice[0].(map[string]any)["urls"] != "stun:custom.example.com:3478" || ice[1].(map[string]any)["urls"] != "turn:custom.example.com:3478" {
		t.Fatalf("expected updated turn server in /api/ice, got %v", ice)
	}

	// 6. Admin user management (create, list, reset password, self-delete block, delete)
	code, created := doJSON(t, "POST", ts.URL+"/api/admin/users", token, map[string]any{
		"username": "family1",
		"password": "initpass123-fixture",
	})
	if code != 200 {
		t.Fatalf("admin create user failed: %d %v", code, created)
	}
	newUID := created["user"].(map[string]any)["id"].(string)

	code, listUsers := doJSON(t, "GET", ts.URL+"/api/admin/users", token, nil)
	if code != 200 || len(listUsers["users"].([]any)) != 2 {
		t.Fatalf("expected 2 users, got %d %v", code, listUsers)
	}

	code, _ = doJSON(t, "POST", ts.URL+"/api/admin/users/"+newUID+"/password", token, map[string]any{
		"new_password": "resetpass456-fixture",
	})
	if code != 200 {
		t.Fatalf("admin reset password failed: %d", code)
	}
	code, _ = doJSON(t, "POST", ts.URL+"/api/auth/login", "", map[string]any{
		"username": "family1",
		"password": "resetpass456-fixture",
	})
	if code != 200 {
		t.Fatalf("login with reset password failed: %d", code)
	}

	adminUID := user["id"].(string)
	code, _ = doJSON(t, "DELETE", ts.URL+"/api/admin/users/"+adminUID, token, nil)
	if code != 400 {
		t.Fatalf("expected 400 when deleting self, got %d", code)
	}
	code, _ = doJSON(t, "DELETE", ts.URL+"/api/admin/users/"+newUID, token, nil)
	if code != 200 {
		t.Fatalf("admin delete user failed: %d", code)
	}
	adminAudit, err := srv.store.ListAuditLogs(adminUID, 200)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"admin.settings": false, "admin.user_create": false, "admin.user_password_reset": false, "admin.user_delete": false,
	}
	for _, row := range adminAudit {
		if _, ok := want[row.Action]; ok {
			want[row.Action] = true
			if strings.Contains(row.Detail, "xpass") || strings.Contains(row.Detail, "initpass123-fixture") || strings.Contains(row.Detail, "resetpass456-fixture") {
				t.Fatalf("credential appeared in audit action %s", row.Action)
			}
		}
	}
	for action, found := range want {
		if !found {
			t.Errorf("missing admin audit action %s", action)
		}
	}
}

func TestSharedPortAndPublicPortOverride(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open sqlite memory db: %v", err)
	}
	defer st.Close()

	srv := NewServer(Config{
		SetupDigest: testSetupDigest(),
		Addr:        ":8080",
		JWTSecret:   "test-secret-shared",
	}, st)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	code, reg := doJSON(t, "POST", ts.URL+"/api/auth/register", "", map[string]any{"setup_token": testSetupToken,
		"username": "admin",
		"password": "password123-fixture",
	})
	if code != 200 {
		t.Fatalf("register failed: %d %v", code, reg)
	}
	token, _ := reg["token"].(string)

	// 1. Docker mapped custom port (e.g. 18080:8080/tcp+udp): follows client-connected port 18080
	reqDocker, _ := http.NewRequest("GET", ts.URL+"/api/ice", nil)
	reqDocker.Header.Set("Authorization", "Bearer "+token)
	reqDocker.Header.Set("X-Forwarded-Host", "203.0.113.10:18080")
	respDocker, err := http.DefaultClient.Do(reqDocker)
	if err != nil {
		t.Fatalf("get /api/ice docker port failed: %v", err)
	}
	var bodyDocker map[string]any
	_ = json.NewDecoder(respDocker.Body).Decode(&bodyDocker)
	respDocker.Body.Close()
	iceDocker := bodyDocker["ice_servers"].([]any)
	stunDocker := iceDocker[0].(map[string]any)["urls"].(string)
	turnEntryDocker := iceDocker[1].(map[string]any)
	if stunDocker != "stun:203.0.113.10:18080" || turnEntryDocker["urls"] != "turn:203.0.113.10:18080" {
		t.Fatalf("expected shared port 18080, got %v", iceDocker)
	}
	if turnEntryDocker["username"] == "" || turnEntryDocker["credential"] == "" {
		t.Fatalf("expected auto-generated TURN credentials in shared mode, got %v", turnEntryDocker)
	}

	// 2. Domain without explicit port (e.g. Nginx HTTPS 443 reverse proxy): falls back to TURNPort 8080
	reqProxy, _ := http.NewRequest("GET", ts.URL+"/api/ice", nil)
	reqProxy.Header.Set("Authorization", "Bearer "+token)
	reqProxy.Header.Set("X-Forwarded-Host", "desk.example.com")
	respProxy, err := http.DefaultClient.Do(reqProxy)
	if err != nil {
		t.Fatalf("get /api/ice domain failed: %v", err)
	}
	var bodyProxy map[string]any
	_ = json.NewDecoder(respProxy.Body).Decode(&bodyProxy)
	respProxy.Body.Close()
	iceProxy := bodyProxy["ice_servers"].([]any)
	if iceProxy[0].(map[string]any)["urls"] != "stun:desk.example.com:8080" || iceProxy[1].(map[string]any)["urls"] != "turn:desk.example.com:8080" {
		t.Fatalf("expected fallback port 8080 for portless host, got %v", iceProxy)
	}

	// 3. Explicit turn_public_port override (e.g. Docker separate UDP 13478) overrides request port while keeping built-in credentials
	code, adm := doJSON(t, "PATCH", ts.URL+"/api/admin/settings", token, map[string]any{
		"turn_public_port": "13478",
	})
	if code != 200 || adm["turn_public_port"] != "13478" {
		t.Fatalf("patch turn_public_port failed: %d %v", code, adm)
	}
	reqOv, _ := http.NewRequest("GET", ts.URL+"/api/ice", nil)
	reqOv.Header.Set("Authorization", "Bearer "+token)
	reqOv.Header.Set("X-Forwarded-Host", "203.0.113.10:18080")
	respOv, err := http.DefaultClient.Do(reqOv)
	if err != nil {
		t.Fatalf("get /api/ice with turn_public_port failed: %v", err)
	}
	var bodyOv map[string]any
	_ = json.NewDecoder(respOv.Body).Decode(&bodyOv)
	respOv.Body.Close()
	iceOv := bodyOv["ice_servers"].([]any)
	turnOv := iceOv[1].(map[string]any)
	if iceOv[0].(map[string]any)["urls"] != "stun:203.0.113.10:13478" || turnOv["urls"] != "turn:203.0.113.10:13478" {
		t.Fatalf("expected turn_public_port 13478 override, got %v", iceOv)
	}
	if turnOv["username"] == "" || turnOv["credential"] == "" {
		t.Fatalf("expected built-in TURN credentials preserved with turn_public_port, got %v", turnOv)
	}
}

func TestCrossAccountDeviceHijackBlockedAndRemotePrefPreserved(t *testing.T) {
	srv, ts := setupTestServer(t)

	// User A registers and creates a device
	code, regA := doJSON(t, "POST", ts.URL+"/api/auth/register", "", map[string]any{"setup_token": testSetupToken,
		"username": "alice",
		"password": "password123-fixture",
	})
	if code != 200 {
		t.Fatalf("register alice failed: %d %v", code, regA)
	}
	tokenA, _ := regA["token"].(string)

	code, first := doJSON(t, "POST", ts.URL+"/api/devices/register", tokenA, map[string]any{
		"id":   "dev_shared_name",
		"name": "MacBook-Pro",
		"os":   "darwin",
	})
	if code != 200 {
		t.Fatalf("alice register device failed: %d", code)
	}
	if first["device"].(map[string]any)["allow_remote_control"] != true {
		t.Fatal("new desktop device should allow remote control")
	}

	// Alice disables remote control
	code, _ = doJSON(t, "PATCH", ts.URL+"/api/devices/dev_shared_name", tokenA, map[string]any{
		"allow_remote_control": false,
	})
	if code != 200 {
		t.Fatalf("alice patch device failed: %d", code)
	}

	// Re-registering without allow_remote_control must preserve false
	code, reReg := doJSON(t, "POST", ts.URL+"/api/devices/register", tokenA, map[string]any{
		"id":   "dev_shared_name",
		"name": "MacBook-Pro",
		"os":   "darwin",
	})
	if code != 200 {
		t.Fatalf("alice re-register device failed: %d %v", code, reReg)
	}
	if reReg["device"].(map[string]any)["allow_remote_control"] != false {
		t.Fatalf("expected allow_remote_control to stay false, got %v", reReg["device"])
	}

	// User B attempts to hijack Alice's device ID -> must be rejected with 403
	if err := srv.store.SetSetting("registration_open", "true"); err != nil {
		t.Fatal(err)
	}
	code, regB := doJSON(t, "POST", ts.URL+"/api/auth/register", "", map[string]any{
		"username": "bob",
		"password": "password123-fixture",
	})
	if code != 200 {
		t.Fatalf("register bob failed: %d %v", code, regB)
	}
	tokenB, _ := regB["token"].(string)

	code, hijack := doJSON(t, "POST", ts.URL+"/api/devices/register", tokenB, map[string]any{
		"id":   "dev_shared_name",
		"name": "Bob-Mac",
		"os":   "darwin",
	})
	if code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-account device hijack, got %d %v", code, hijack)
	}

	// Alice's device must still exist under Alice
	code, listA := doJSON(t, "GET", ts.URL+"/api/devices", tokenA, nil)
	if code != 200 || len(listA["devices"].([]any)) != 1 {
		t.Fatalf("expected alice device intact, got %d %v", code, listA)
	}

	// Untrusted X-Forwarded-Host must not mutate the global TURN relay IP when PublicHost is empty
	turnSrv, err := relay.Start("127.0.0.1:0", "", "xdesk.local", 49210, 49220, func() (string, string) {
		return srv.embeddedTURNCredentials()
	}, srv.validTURNSession)
	if err != nil {
		t.Fatalf("start embedded turn failed: %v", err)
	}
	defer turnSrv.Close()
	beforeIP := turnSrv.CurrentRelayIP()
	srv.SetRelay(turnSrv)

	req, _ := http.NewRequest("GET", ts.URL+"/api/ice", nil)
	req.Header.Set("Authorization", "Bearer "+tokenA)
	req.Header.Set("X-Forwarded-Host", "198.51.100.99:8080")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get /api/ice failed: %v", err)
	}
	resp.Body.Close()

	if afterIP := turnSrv.CurrentRelayIP(); afterIP != beforeIP {
		t.Fatalf("expected global relay IP unchanged (%s), got %s", beforeIP, afterIP)
	}
	const configuredIP = "198.51.100.42"
	if code, _ := doJSON(t, "PATCH", ts.URL+"/api/admin/settings", tokenA, map[string]string{"public_host": configuredIP}); code != http.StatusOK || turnSrv.CurrentRelayIP() != configuredIP {
		t.Fatalf("setting public host did not update relay IP: %d %q", code, turnSrv.CurrentRelayIP())
	}
	if code, _ := doJSON(t, "PATCH", ts.URL+"/api/admin/settings", tokenA, map[string]string{"public_host": ""}); code != http.StatusOK || turnSrv.CurrentRelayIP() == configuredIP {
		t.Fatalf("clearing public host did not restore automatic relay IP: %d %q", code, turnSrv.CurrentRelayIP())
	}
}

func TestFirstAdminAutoDetectAndEnvDefaultPreservation(t *testing.T) {
	// Case 1: First admin registers via public host + custom port (no env vars) -> auto-detects both
	st1, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st1.Close()

	srv1 := NewServer(Config{
		SetupDigest: testSetupDigest(),
		Addr:        ":8080",
		JWTSecret:   "test-secret-auto",
	}, st1)
	ts1 := httptest.NewServer(srv1)
	defer ts1.Close()

	body, _ := json.Marshal(map[string]any{"setup_token": testSetupToken, "username": "admin", "password": "password123-fixture"})
	reqReg, _ := http.NewRequest("POST", ts1.URL+"/api/auth/register", bytes.NewReader(body))
	reqReg.Header.Set("Content-Type", "application/json")
	reqReg.Header.Set("X-Forwarded-Host", "203.0.113.20:18080")
	respReg, err := http.DefaultClient.Do(reqReg)
	if err != nil {
		t.Fatal(err)
	}
	var regOut map[string]any
	_ = json.NewDecoder(respReg.Body).Decode(&regOut)
	respReg.Body.Close()
	token1, _ := regOut["token"].(string)

	code, adm1 := doJSON(t, "GET", ts1.URL+"/api/admin/settings", token1, nil)
	if code != 200 || adm1["public_host"] != "203.0.113.20" || adm1["turn_public_port"] != "18080" {
		t.Fatalf("expected auto-detected public_host=203.0.113.20 turn_public_port=18080, got %d %v", code, adm1)
	}

	// Case 2: Saving unchanged env defaults must store "" in SQLite (not freeze env vars)
	st2, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	srv2 := NewServer(Config{
		SetupDigest:    testSetupDigest(),
		Addr:           ":8080",
		JWTSecret:      "test-secret-env",
		PublicHost:     "desk.example.com",
		TURNPublicPort: "18080",
	}, st2)
	ts2 := httptest.NewServer(srv2)
	defer ts2.Close()

	_, reg2 := doJSON(t, "POST", ts2.URL+"/api/auth/register", "", map[string]any{"setup_token": testSetupToken,
		"username": "admin",
		"password": "password123-fixture",
	})
	token2, _ := reg2["token"].(string)

	code, adm2 := doJSON(t, "PATCH", ts2.URL+"/api/admin/settings", token2, map[string]any{
		"public_host":      "desk.example.com",
		"turn_public_port": "18080",
		"stun_url":         "",
	})
	if code != 200 || adm2["public_host"] != "desk.example.com" || adm2["turn_public_port"] != "18080" {
		t.Fatalf("expected env defaults preserved in response, got %d %v", code, adm2)
	}
	if rawHost, _ := st2.GetSetting("public_host", ""); rawHost != "" {
		t.Fatalf("expected empty public_host in sqlite when matching env default, got %q", rawHost)
	}
	if rawPort, _ := st2.GetSetting("turn_public_port", ""); rawPort != "" {
		t.Fatalf("expected empty turn_public_port in sqlite when matching env default, got %q", rawPort)
	}

	// Case 3: Device version persisted via register API
	code, devRes := doJSON(t, "POST", ts2.URL+"/api/devices/register", token2, map[string]any{
		"id":      "dev_ver_test",
		"name":    "Mac-Studio",
		"os":      "darwin",
		"version": "0.3.1",
	})
	if code != 200 || devRes["device"].(map[string]any)["version"] != "0.3.1" {
		t.Fatalf("expected device version 0.3.1 persisted, got %d %v", code, devRes)
	}
}

func localTLSFiles(t *testing.T) (string, string, *x509.Certificate) {
	t.Helper()
	https := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer https.Close()
	cert := https.TLS.Certificates[0]
	dir := t.TempDir()
	certFile := filepath.Join(dir, "certificate.pem")
	keyFile := filepath.Join(dir, "key.pem")
	privateKey, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string][]byte{
		certFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}),
		keyFile:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKey}),
	} {
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return certFile, keyFile, https.Certificate()
}

func TestTURNOverTLSAllocation(t *testing.T) {
	certFile, keyFile, leaf := localTLSFiles(t)
	listener, address, err := optionalTURNTLSListener(certFile, keyFile, "127.0.0.1", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if address != "turns:"+listener.Addr().String()+"?transport=tcp" {
		t.Fatal(address)
	}
	app, api := setupTestServer(t)
	code, login := doJSON(t, "POST", api.URL+"/api/auth/register", "", map[string]string{"setup_token": testSetupToken, "username": "turn-fixture", "password": "test-password-fixture"})
	if code != http.StatusOK {
		t.Fatalf("register TURN fixture: %d", code)
	}
	token := login["token"].(string)
	code, ice := doJSON(t, "GET", api.URL+"/api/ice", token, nil)
	if code != http.StatusOK {
		t.Fatalf("issue TURN credentials: %d", code)
	}
	creds := ice["ice_servers"].([]any)[1].(map[string]any)
	username, password := creds["username"].(string), creds["credential"].(string)
	_, sessions := doJSON(t, "GET", api.URL+"/api/auth/sessions", token, nil)
	server, err := relay.Start("127.0.0.1:0", "127.0.0.1", "xdesk.local", 0, 0,
		app.embeddedTURNCredentials, app.validTURNSession, listener)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	allocate := func(username, password string) error {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", listener.Addr().String(),
			&tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12})
		if err != nil {
			return err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		client, err := turn.NewClient(&turn.ClientConfig{
			Conn: turn.NewSTUNConn(conn), TURNServerAddr: listener.Addr().String(), Username: username, Password: password,
		})
		if err != nil {
			return err
		}
		defer client.Close()
		if err := client.Listen(); err != nil {
			return err
		}
		allocation, err := client.Allocate()
		if err == nil {
			_ = allocation.Close()
		}
		return err
	}
	if err := allocate(username, password); err != nil {
		t.Fatal(err)
	}
	code, _ = doJSON(t, "POST", api.URL+"/api/devices/register", token, map[string]string{"id": "turn-host"})
	if code != http.StatusOK {
		t.Fatalf("register TURN host: %d", code)
	}
	host := fixtureHostCredential(t, api.URL, token, "turn-host")
	code, hostICE := doJSON(t, "GET", api.URL+"/api/ice", host, nil)
	if code != http.StatusOK {
		t.Fatalf("issue host TURN credentials: %d", code)
	}
	hostCreds := hostICE["ice_servers"].([]any)[1].(map[string]any)
	hostUser, hostPassword := hostCreds["username"].(string), hostCreds["credential"].(string)
	code, _ = doJSON(t, "DELETE", api.URL+"/api/auth/sessions/"+sessions["current_session_id"].(string), token, nil)
	if code != http.StatusOK {
		t.Fatalf("revoke TURN fixture: %d", code)
	}
	if err := allocate(username, password); err == nil || !strings.Contains(err.Error(), "Allocate error response") {
		t.Fatalf("expected a TURN allocation rejection after revocation, got %v", err)
	}
	if err := allocate(hostUser, hostPassword); err != nil {
		t.Fatalf("independent host TURN allocation: %v", err)
	}
	code, _ = doJSON(t, "DELETE", api.URL+"/api/devices/turn-host/host-credential", host, nil)
	if code != http.StatusOK {
		t.Fatalf("revoke TURN host: %d", code)
	}
	if err := allocate(hostUser, hostPassword); err == nil || !strings.Contains(err.Error(), "Allocate error response") {
		t.Fatalf("expected TURN rejection after host revocation, got %v", err)
	}
}

func TestDisabledEmbeddedICEUsesOnlyConfiguredServices(t *testing.T) {
	s := newTestServer(t)
	s.cfg.DisableEmbeddedTURN = true
	for _, tc := range []struct {
		stun, turn string
		want       int
	}{{"", "", 0}, {"stun:desk.test:3478", "", 1}, {"", "turn:desk.test:3478", 1}} {
		s.cfg.STUNURL, s.cfg.TURNURL = tc.stun, tc.turn
		w := httptest.NewRecorder()
		s.handleICE(w, httptest.NewRequest("GET", "http://desk.test/api/ice", nil))
		var response struct {
			Servers []struct {
				URLs string `json:"urls"`
			} `json:"ice_servers"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Servers == nil || len(response.Servers) != tc.want {
			t.Fatalf("unexpected ICE configuration %s (%v)", w.Body, err)
		}
		if tc.want == 1 && response.Servers[0].URLs != tc.stun+tc.turn {
			t.Fatalf("unexpected ICE endpoint %s", w.Body)
		}
	}
}

func TestICESettingsResolveOneSnapshotAndReloadOnNextRequest(t *testing.T) {
	s := newTestServer(t)
	s.cfg.STUNURL = "  stun:default.test:3478  "
	if err := s.store.SetSettings(map[string]string{
		"public_host": "old.test", "turn_public_port": "5432", "stun_url": "  ",
		"turn_url": "turn:old.test:5432", "turn_user": "first", "turn_pass": "first-pass",
	}); err != nil {
		t.Fatal(err)
	}
	prior := s.effectiveICEConfig()
	if err := s.store.SetSettings(map[string]string{
		"public_host": "new.test", "turn_public_port": "6543", "stun_url": "stun:new.test:6543",
		"turn_url": "turn:new.test:6543", "turn_user": "second", "turn_pass": "second-pass",
	}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "http://desk.test/api/ice", nil)
	stun, turn, user, pass := s.resolveEffectiveICE(r, prior)
	if prior.publicHost != "old.test" || prior.publicPort != "5432" || stun != "stun:default.test:3478" ||
		turn != "turn:old.test:5432" || user != "first" || pass != "first-pass" {
		t.Fatal("mixed old settings with later admin changes")
	}
	current := s.effectiveICEConfig()
	stun, turn, user, pass = s.resolveEffectiveICE(r, current)
	if current.publicHost != "new.test" || current.publicPort != "6543" || stun != "stun:new.test:6543" ||
		turn != "turn:new.test:6543" || user != "second" || pass != "second-pass" {
		t.Fatal("admin changes not visible to the next ICE request")
	}
}
