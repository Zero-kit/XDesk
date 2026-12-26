package viewer

type ViewerMetrics struct {
	MediaBytes     uint64 `json:"media_bytes"`
	TargetKbps     int    `json:"target_kbps"`
	EncoderKbps    int    `json:"encoder_kbps"`
	VideoSendKbps  int    `json:"video_send_kbps"`
	VideoLimitKbps int    `json:"video_limit_kbps"`
	ModeID         string `json:"mode_id"`
	Mode           string `json:"mode"`
	RemoteIP       string `json:"remote_ip"`
	Codec          string `json:"codec"`
	Width          int    `json:"width"`
	Height         int    `json:"height"`
	FPS            int    `json:"fps"`
	FPSCap         int    `json:"fps_cap"`
	BitrateKbps    int    `json:"bitrate_kbps"`
	RTTMs          int64  `json:"rtt_ms"`
	Dropped        int64  `json:"dropped"`
	Quality        string `json:"quality"`
	AudioOn        bool   `json:"audio_on"`
	Pipeline       string `json:"pipeline"`
	FPSHistory     []int  `json:"fps_history"`
	RTTHistory     []int  `json:"rtt_history"`
}
