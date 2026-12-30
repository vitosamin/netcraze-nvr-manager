package probe

import "testing"

func TestParseOutputValid(t *testing.T) {
	info, err := parseOutput([]byte(`{
		"streams":[{"codec_name":"h264","width":1920,"height":1080,"avg_frame_rate":"20/1","r_frame_rate":"90000/1","bit_rate":"4096000"}],
		"format":{"bit_rate":"4200000"}
	}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.Width != 1920 || info.Height != 1080 {
		t.Fatalf("size = %dx%d, want 1920x1080", info.Width, info.Height)
	}
	if info.FPS != 20 {
		t.Fatalf("fps = %v, want 20", info.FPS)
	}
	if info.Bitrate != 4096000 {
		t.Fatalf("bitrate = %d, want 4096000", info.Bitrate)
	}
}

func TestParseOutputRejectsEmptyVideo(t *testing.T) {
	// This is what ffprobe returns when the camera's only RTSP connection is
	// already busy: an H.264 stream with zero dimensions and a timebase as fps.
	info, err := parseOutput([]byte(`{
		"streams":[{"codec_name":"h264","width":0,"height":0,"avg_frame_rate":"0/0","r_frame_rate":"90000/1","bit_rate":"64000"}],
		"format":{"bit_rate":"64000"}
	}`))
	if err == nil {
		t.Fatalf("expected error for empty video, got info %+v", info)
	}
}

func TestParseOutputFallbacks(t *testing.T) {
	info, err := parseOutput([]byte(`{
		"streams":[{"codec_name":"h264","width":640,"height":360,"avg_frame_rate":"0/0","r_frame_rate":"10/1"}],
		"format":{"bit_rate":"512000"}
	}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.FPS != 10 {
		t.Fatalf("fps = %v, want 10", info.FPS)
	}
	if info.Bitrate != 512000 {
		t.Fatalf("bitrate = %d, want 512000", info.Bitrate)
	}
}
