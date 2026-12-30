// Package probe runs ffprobe against an RTSP stream and parses basic video
// parameters. It is used only on explicit checks and on a slow periodic timer.
package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
)

type Info struct {
	Codec    string    `json:"codec"`
	Width    int       `json:"width"`
	Height   int       `json:"height"`
	FPS      float64   `json:"fps"`
	Bitrate  int64     `json:"bitrate"`
	ProbedAt time.Time `json:"probed_at"`
}

type rawProbe struct {
	Streams []struct {
		CodecName    string `json:"codec_name"`
		Width        int    `json:"width"`
		Height       int    `json:"height"`
		AvgFrameRate string `json:"avg_frame_rate"`
		RFrameRate   string `json:"r_frame_rate"`
		BitRate      string `json:"bit_rate"`
	} `json:"streams"`
	Format struct {
		BitRate string `json:"bit_rate"`
	} `json:"format"`
}

func Probe(ctx context.Context, binary, streamURL string, timeout time.Duration) (Info, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := []string{
		"-v", "error",
		"-rtsp_transport", "tcp",
		"-timeout", strconv.FormatInt(timeout.Microseconds(), 10),
		"-select_streams", "v:0",
		"-show_entries", "stream=codec_name,width,height,avg_frame_rate,r_frame_rate,bit_rate:format=bit_rate",
		"-of", "json",
		"-i", streamURL,
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Info{}, fmt.Errorf("ffprobe: таймаут %s", timeout)
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 300 {
			msg = msg[:300]
		}
		if msg == "" {
			msg = err.Error()
		}
		return Info{}, fmt.Errorf("ffprobe: %s", logx.Redact(msg))
	}
	return parseOutput(stdout.Bytes())
}

func parseOutput(data []byte) (Info, error) {
	var raw rawProbe
	if err := json.Unmarshal(data, &raw); err != nil {
		return Info{}, fmt.Errorf("ffprobe: некорректный JSON: %w", err)
	}
	if len(raw.Streams) == 0 {
		return Info{}, errors.New("ffprobe: видеопоток не найден")
	}
	s := raw.Streams[0]
	if s.Width <= 0 || s.Height <= 0 {
		return Info{}, errors.New("ffprobe: камера не отдала видеокадры (поток занят или недоступен)")
	}
	out := Info{
		Codec:    strings.ToLower(s.CodecName),
		Width:    s.Width,
		Height:   s.Height,
		FPS:      parseRational(s.AvgFrameRate),
		Bitrate:  parseBitrate(s.BitRate),
		ProbedAt: time.Now(),
	}
	if out.FPS == 0 {
		out.FPS = parseRational(s.RFrameRate)
	}
	if out.Bitrate == 0 {
		out.Bitrate = parseBitrate(raw.Format.BitRate)
	}
	if out.Codec == "" {
		return Info{}, errors.New("ffprobe: кодек не определён")
	}
	return out, nil
}

func parseRational(v string) float64 {
	parts := strings.Split(v, "/")
	if len(parts) != 2 {
		f, _ := strconv.ParseFloat(v, 64)
		return f
	}
	num, _ := strconv.ParseFloat(parts[0], 64)
	den, _ := strconv.ParseFloat(parts[1], 64)
	if den == 0 {
		return 0
	}
	return num / den
}

func parseBitrate(v string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if n < 0 {
		return 0
	}
	return n
}
