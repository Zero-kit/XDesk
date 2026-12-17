package stream

import (
	"net/http"
	"time"
)

var APIClient = &http.Client{Timeout: 10 * time.Second}
