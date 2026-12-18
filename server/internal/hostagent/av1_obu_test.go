package hostagent

import "testing"

func TestIsAV1Keyframe(t *testing.T) {
	// Sequence header OBU: type=1 (0b0001 -> 0x08), has_size=1 (0x02) -> 0x0A, size=2, payload=[0x00,0x00]
	seq := []byte{0x0A, 0x02, 0x00, 0x00}
	if !IsAV1Keyframe(seq) {
		t.Fatal("expected sequence header OBU to be detected as keyframe")
	}

	// Frame OBU: type=6 (0b0110 -> 0x30), has_size=1 (0x02) -> 0x32, size=2, payload=[0x00,0x00] (show_existing=0, frame_type=KEY_FRAME=0)
	keyFrame := []byte{0x32, 0x02, 0x00, 0x00}
	if !IsAV1Keyframe(keyFrame) {
		t.Fatal("expected KEY_FRAME OBU to be detected as keyframe")
	}

	// Inter frame OBU: type=6, has_size=1, size=2, payload=[0x20,0x00] (show_existing=0, frame_type=INTER_FRAME=1)
	interFrame := []byte{0x32, 0x02, 0x20, 0x00}
	if IsAV1Keyframe(interFrame) {
		t.Fatal("expected INTER_FRAME OBU not to be detected as keyframe")
	}

	// show_existing_frame=1: payload=[0x80, 0x00]
	existing := []byte{0x32, 0x02, 0x80, 0x00}
	if IsAV1Keyframe(existing) {
		t.Fatal("expected show_existing_frame OBU not to be detected as keyframe")
	}
}
