package winvideo

// NV12Planes returns the luma and interleaved chroma planes of a top-down
// NV12 surface. The UV plane starts after all pitched luma rows.
func NV12Planes(data []byte, width, height, pitch int) (y, uv []byte, ok bool) {
	if width <= 0 || height <= 0 || width > 16384 || height > 16384 ||
		width%2 != 0 || height%2 != 0 || pitch < width || pitch > 1<<30 {
		return nil, nil, false
	}
	uvStart := uint64(pitch) * uint64(height)
	end := uvStart + uint64(pitch)*uint64(height/2-1) + uint64(width)
	if end > uint64(len(data)) {
		return nil, nil, false
	}
	return data[:uvStart], data[uvStart:end], true
}
