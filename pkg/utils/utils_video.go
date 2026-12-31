package utils

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const videoProbeTimeout = 15 * time.Second

type Video struct {
	Width    float64
	Height   float64
	Duration float64
}

func ReadVideoInfo(path string) (*Video, error) {
	ctx, cancel := context.WithTimeout(context.Background(), videoProbeTimeout)
	defer cancel()
	return ReadVideoInfoContext(ctx, path)
}

// ReadVideoInfoContext probes the first video stream using ffprobe.
func ReadVideoInfoContext(ctx context.Context, path string) (*Video, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	output, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height,duration", "-of", "csv=p=0", "-i", path).Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("ffprobe: %w", err)
	}
	return parseVideoInfo(output)
}

func parseVideoInfo(output []byte) (*Video, error) {
	fields := strings.Split(strings.TrimSpace(string(output)), ",")
	var video Video
	metadata := [...]struct {
		name  string
		value *float64
	}{{"width", &video.Width}, {"height", &video.Height}, {"duration", &video.Duration}}
	if len(fields) != len(metadata) {
		return nil, fmt.Errorf("unexpected ffprobe output: %q", output)
	}
	for i, field := range metadata {
		value, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return nil, fmt.Errorf("parse ffprobe %s: %w", field.name, err)
		}
		*field.value = value
	}
	return &video, nil
}
