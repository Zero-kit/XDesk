package hostagent

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
)

// Match the desktop's JSON account scope. The SCM token only selects a local
// file here. The server still verifies that token on registration.
func serviceAccountIdentityPath(serverURL, token, settingsPath string) string {
	serverURL = strings.TrimRight(serverURL, "/")
	if serverURL == "" || !filepath.IsAbs(settingsPath) {
		return ""
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		UserID string `json:"sub"`
	}
	if err != nil || json.Unmarshal(payload, &claims) != nil || claims.UserID == "" {
		return ""
	}
	var scope bytes.Buffer
	encoder := json.NewEncoder(&scope)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode([2]string{serverURL, claims.UserID}); err != nil {
		return ""
	}
	digest := sha256.Sum256(bytes.TrimSuffix(scope.Bytes(), []byte("\n")))
	return filepath.Join(filepath.Dir(settingsPath), fmt.Sprintf("local_device_identity-%x.json", digest))
}

func decodeServiceDeviceID(file io.Reader, previous string) string {
	const maxSize = 1024
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	var identity struct {
		ID string `json:"id"`
	}
	if err != nil || len(data) > maxSize || json.Unmarshal(data, &identity) != nil {
		return previous
	}
	id, ok := strings.CutPrefix(identity.ID, "dev_")
	if !ok || len(id) != 32 {
		return previous
	}
	if _, err := hex.DecodeString(id); err != nil {
		return previous
	}
	return identity.ID
}

func serviceWorkerDeviceArgs(workerArgs []string, deviceID string) []string {
	if deviceID == "" {
		return workerArgs
	}
	return append(slices.Clone(workerArgs), "-id", deviceID)
}
