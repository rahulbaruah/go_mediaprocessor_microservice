package media

import (
	"context"
	"errors"
	"image/jpeg"
	"os"
	"path/filepath"
	"strconv"

	"go_mediaprocessor_microservice/internal/processor"
)

func extractPoster(ctx context.Context, source, directory string, index int, duration float64) (string, error) {
	const stage = "poster"
	positions := []string{""}
	if duration > 1 {
		positions = []string{"1", ""}
	}
	output := filepath.Join(directory, "frame.jpg")
	for _, seconds := range positions {
		if err := os.Remove(output); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", processor.Fail(processor.InternalError, stage, "Cannot clear the temporary poster.")
		}
		var args []string
		if seconds != "" {
			args = append(args, "-ss", seconds)
		}
		args = append(args, "-map", "0:"+strconv.Itoa(index), "-frames:v", "1",
			"-vf", "scale=w='max(1,trunc(iw*min(sar,1)))':h='max(1,trunc(ih/max(sar,1)))',setsar=1",
			"-c:v", "mjpeg", "-threads:v", "2", "-q:v", "2", "-update", "1", output)
		err := ffmpeg(ctx, source, stage, processor.PosterFailed, maxFrameBytes, movInput(maxImagePixels), args)
		if err == nil {
			_, err = outputSize(output, maxFrameBytes, stage, processor.PosterFailed)
		}
		if err == nil && decodableJPEG(output) {
			return output, nil
		}
		var failure *processor.Failure
		if errors.As(err, &failure) && failure.Code != processor.PosterFailed {
			return "", err
		}
	}
	return "", processor.Fail(processor.PosterFailed, stage, "No decodable poster frame could be extracted.")
}

func decodableJPEG(filename string) bool {
	file, err := os.Open(filename)
	if err != nil {
		return false
	}
	defer file.Close()
	_, err = jpeg.Decode(file)
	return err == nil
}
