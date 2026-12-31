package media

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go_mediaprocessor_microservice/internal/processor"
)

const (
	maxVideoBytes       = 256 * processor.MiB
	maxFrameBytes       = 32 * processor.MiB
	maxVideoSeconds     = 300
	maxFrameRate        = 60
	maxVideoPixels      = 8_847_360 // 4096 x 2160
	maxVideoPixelFrames = 40_000_000_000
)

type videoProbe struct {
	Format struct {
		Duration string `json:"duration"`
		Tags     struct {
			MajorBrand string `json:"major_brand"`
		} `json:"tags"`
	} `json:"format"`
	Streams []stream `json:"streams"`
}

type stream struct {
	Index      int    `json:"index"`
	Type       string `json:"codec_type"`
	Codec      string `json:"codec_name"`
	Pixel      string `json:"pix_fmt"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	SAR        string `json:"sample_aspect_ratio"`
	AverageFPS string `json:"avg_frame_rate"`
	NominalFPS string `json:"r_frame_rate"`
	Duration   string `json:"duration"`
	Frames     string `json:"nb_frames"`
	Channels   int    `json:"channels"`
	SampleRate string `json:"sample_rate"`
	Flags      struct {
		CoverArt int `json:"attached_pic"`
	} `json:"disposition"`
	SideData []struct {
		Rotation *float64 `json:"rotation"`
	} `json:"side_data_list"`
}

func probe(ctx context.Context, filename, stage string, code processor.Code) (videoProbe, error) {
	var info videoProbe
	data, err := run(ctx, filepath.Dir(filename), stage, code, 0, "/usr/bin/ffprobe",
		"-v", "error", "-protocol_whitelist", "file", "-max_alloc", "268435456", "-threads", "2",
		"-max_pixels", strconv.Itoa(maxImagePixels), "-f", "mov", "-enable_drefs", "0", "-of", "json", "-show_entries",
		"format=duration:format_tags=major_brand:stream=index,codec_type,codec_name,pix_fmt,width,height,sample_aspect_ratio,avg_frame_rate,r_frame_rate,duration,nb_frames,channels,sample_rate:stream_disposition=attached_pic:stream_side_data=rotation",
		filename)
	if err != nil {
		return info, err
	}
	if err := json.Unmarshal(data, &info); err != nil {
		return info, processor.Fail(code, stage, "Cannot read media probe results.")
	}
	return info, nil
}

func (p videoProbe) tracks() (video, audio *stream) {
	for i := range p.Streams {
		track := &p.Streams[i]
		switch {
		case video == nil && track.Type == "video" && track.Flags.CoverArt == 0:
			video = track
		case audio == nil && track.Type == "audio":
			audio = track
		}
	}
	return video, audio
}

func positiveNumber(value string) float64 {
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || n <= 0 || math.IsInf(n, 0) || math.IsNaN(n) {
		return 0
	}
	return n
}

func ratio(value, separator string) float64 {
	left, right, ok := strings.Cut(value, separator)
	a, b := positiveNumber(left), positiveNumber(right)
	if !ok || a == 0 || b == 0 || math.IsInf(a/b, 0) {
		return 0
	}
	return a / b
}

func (s stream) rotation() (int, bool) {
	for _, side := range s.SideData {
		if side.Rotation != nil {
			angle := *side.Rotation
			rounded := math.Round(angle/90) * 90
			return int(math.Mod(rounded+360, 360)), math.Abs(rounded-angle) < 0.01
		}
	}
	return 0, true
}

func (s stream) dimensions() (int, int, bool) {
	sar := ratio(s.SAR, ":")
	if s.SAR == "" || s.SAR == "N/A" || s.SAR == "0:1" {
		sar = 1
	}
	rotation, valid := s.rotation()
	if !valid || sar < 1.0/16 || sar > 16 {
		return 0, 0, false
	}
	width, height := s.Width, s.Height
	displayRatio := float64(width) * sar / float64(height)
	if rotation == 90 || rotation == 270 {
		width, height = height, width
		displayRatio = 1 / displayRatio
	}
	maxWidth, maxHeight := float64(min(width, 1920)), float64(min(height, 1080))
	w := min(maxWidth, maxHeight*displayRatio)
	h := w / displayRatio
	outWidth, outHeight := 2*int(math.Floor(w/2+1e-8)), 2*int(math.Floor(h/2+1e-8))
	return outWidth, outHeight, outWidth >= 2 && outHeight >= 2
}

func mp4Brand(brand string) bool {
	if len(brand) != 4 {
		return false
	}
	if brand == "isom" || brand == "avc1" || brand == "dash" || brand == "M4V " || brand == "MSNV" || brand == "F4V " {
		return true
	}
	return (strings.HasPrefix(brand, "iso") || strings.HasPrefix(brand, "mp4")) && brand[3] >= '0' && brand[3] <= '9'
}

func (Tools) Video(ctx context.Context, source, directory string, generatePoster bool) (processor.Asset, string, error) {
	asset := processor.Asset{}
	info, err := probe(ctx, source, "probe", processor.InvalidMedia)
	if err != nil {
		return asset, "", err
	}
	if !mp4Brand(info.Format.Tags.MajorBrand) {
		return asset, "", processor.Fail(processor.Unsupported, "probe", "Video must be an MP4 container.")
	}
	video, audio := info.tracks()
	if video == nil || video.Codec == "" || video.Width <= 0 || video.Height <= 0 {
		return asset, "", processor.Fail(processor.InvalidMedia, "probe", "No valid video stream was found.")
	}
	duration := positiveNumber(video.Duration)
	containerDuration := positiveNumber(info.Format.Duration)
	avg, nominal := ratio(video.AverageFPS, "/"), ratio(video.NominalFPS, "/")
	if duration == 0 || containerDuration == 0 || avg == 0 || nominal == 0 ||
		audio != nil && (audio.Codec == "" || audio.Channels <= 0 || positiveNumber(audio.SampleRate) == 0) {
		return asset, "", processor.Fail(processor.InvalidMedia, "probe", "Invalid duration, frame rate or audio stream.")
	}
	pixels := float64(video.Width) * float64(video.Height)
	maxFrames := min(maxVideoSeconds*maxFrameRate, int(math.Floor(maxVideoPixelFrames/pixels)))
	if duration > maxVideoSeconds || containerDuration > maxVideoSeconds || max(avg, nominal) > maxFrameRate ||
		pixels > maxVideoPixels || max(duration*avg, positiveNumber(video.Frames)) > float64(maxFrames)+0.01 {
		return asset, "", processor.Fail(processor.BudgetExceeded, "probe", "Video exceeds the duration, frame rate or decoded workload budget.")
	}
	width, height, valid := video.dimensions()
	if !valid {
		return asset, "", processor.Fail(processor.InvalidMedia, "probe", "Video display aspect ratio or rotation is unsupported.")
	}
	output := filepath.Join(directory, "video.mp4")
	if err := encodeVideo(ctx, source, output, video, audio, width, height, maxFrames); err != nil {
		return asset, "", err
	}
	n, err := verifyVideo(ctx, output, width, height, duration, maxFrames, audio != nil)
	if err != nil {
		return asset, "", err
	}
	asset = processor.Asset{ScreenSize: "xl", Width: width, Height: height, MIMEType: "video/mp4", Bytes: n}
	if !generatePoster {
		return asset, "", nil
	}
	frame, err := extractPoster(ctx, source, directory, video.Index, duration)
	return asset, frame, err
}

func encodeVideo(ctx context.Context, source, output string, video, audio *stream, width, height, maxFrames int) error {
	args := []string{"-map", "0:" + strconv.Itoa(video.Index), "-map_metadata", "-1", "-map_chapters", "-1", "-sn", "-dn",
		"-vf", "scale=" + strconv.Itoa(width) + ":" + strconv.Itoa(height) + ",setsar=1",
		"-c:v", "libx264", "-crf", "23", "-preset", "medium", "-threads:v", "2", "-pix_fmt", "yuv420p",
		"-map_metadata:s", "-1", "-fps_mode", "passthrough", "-frames:v", strconv.Itoa(maxFrames + 1),
		"-t", strconv.Itoa(maxVideoSeconds + 1), "-movflags", "+faststart"}
	if audio != nil {
		args = append(args, "-map", "0:"+strconv.Itoa(audio.Index), "-c:a", "aac", "-b:a", "128k", "-threads:a", "2")
	}
	// Decoders may align coded dimensions up to macroblock boundaries.
	alignedPixels := ((video.Width + 63) / 64 * 64) * ((video.Height + 63) / 64 * 64)
	return ffmpeg(ctx, source, "encode", processor.EncodeFailed, maxVideoBytes, movInput(alignedPixels), append(args, output))
}

func verifyVideo(ctx context.Context, output string, width, height int, duration float64, maxFrames int, hasAudio bool) (int64, error) {
	const stage = "verify"
	n, err := outputSize(output, maxVideoBytes, stage, processor.EncodeFailed)
	if err != nil {
		return 0, err
	}
	info, err := probe(ctx, output, stage, processor.EncodeFailed)
	if err != nil {
		return 0, err
	}
	video, audio := info.tracks()
	if video == nil {
		return 0, processor.Fail(processor.EncodeFailed, stage, "Encoded file is missing its video stream.")
	}
	frames := positiveNumber(video.Frames)
	if frames > float64(maxFrames) || positiveNumber(info.Format.Duration) > maxVideoSeconds+0.1 {
		return 0, processor.Fail(processor.BudgetExceeded, stage, "Encoded video exceeded the frame or duration budget.")
	}
	expectedTracks := 1
	if hasAudio {
		expectedTracks++
	}
	outputDuration := positiveNumber(video.Duration)
	outputFPS := ratio(video.AverageFPS, "/")
	rotation, validRotation := video.rotation()
	if len(info.Streams) != expectedTracks || video.Codec != "h264" || video.Pixel != "yuv420p" ||
		video.Width != width || video.Height != height || video.SAR != "1:1" || !validRotation || rotation != 0 ||
		frames == 0 || outputFPS == 0 || outputDuration == 0 || math.Abs(outputDuration-duration) > max(0.1, 1/outputFPS) ||
		hasAudio != (audio != nil) || audio != nil && (audio.Codec != "aac" || audio.Channels <= 0) || !fastStart(output, n) {
		return 0, processor.Fail(processor.EncodeFailed, stage, "Encoded MP4 does not match the output profile.")
	}
	args := []string{"-map", "0:v:0", "-map", "0:a:0?", "-frames:v", "1", "-f", "null", "-"}
	if err := ffmpeg(ctx, output, stage, processor.EncodeFailed, 0, movInput(maxVideoPixels), args); err != nil {
		return 0, err
	}
	return n, nil
}

func fastStart(filename string, length int64) bool {
	file, err := os.Open(filename)
	if err != nil {
		return false
	}
	defer file.Close()
	moov := false
	for remaining := length; remaining >= 8; {
		var header [8]byte
		if _, err := io.ReadFull(file, header[:]); err != nil {
			return false
		}
		size, headerSize := uint64(binary.BigEndian.Uint32(header[:4])), uint64(8)
		box := string(header[4:])
		switch size {
		case 0:
			size = uint64(remaining)
		case 1:
			if _, err := io.ReadFull(file, header[:]); err != nil {
				return false
			}
			size, headerSize = binary.BigEndian.Uint64(header[:]), 16
		}
		if size < headerSize || size > uint64(remaining) {
			return false
		}
		if box == "mdat" {
			return moov
		}
		moov = moov || box == "moov"
		if _, err := file.Seek(int64(size-headerSize), io.SeekCurrent); err != nil {
			return false
		}
		remaining -= int64(size)
	}
	return false
}
