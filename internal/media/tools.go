package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"go_mediaprocessor_microservice/internal/processor"
)

type Tools struct{}

type limitedBuffer struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := b.limit - b.Len(); len(p) > remaining {
		b.exceeded = true
		p = p[:remaining]
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}

func run(ctx context.Context, directory, stage string, code processor.Code, fileLimit int64, binary string, args ...string) ([]byte, error) {
	if fileLimit > 0 {
		args = append([]string{"--fsize=" + strconv.FormatInt(fileLimit, 10), "--", binary}, args...)
		binary = "/usr/bin/prlimit"
	}
	command := exec.CommandContext(ctx, binary, args...)
	command.Dir = directory
	command.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "TMPDIR=" + directory, "VIPS_CONCURRENCY=2", "VIPS_DISC_THRESHOLD=256m"}
	stdout := limitedBuffer{limit: 256 * 1024}
	stderr := limitedBuffer{limit: 8 * 1024}
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	if ctx.Err() != nil {
		return nil, processor.Fail(processor.BudgetExceeded, stage, "The media processing deadline was exceeded.")
	}
	if stdout.exceeded {
		return nil, processor.Fail(processor.BudgetExceeded, stage, "Native tool output exceeded the inspection budget.")
	}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, processor.Fail(processor.InternalError, stage, "Cannot start a required native tool.")
		}
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() && status.Signal() == syscall.SIGXFSZ ||
			bytes.Contains(stderr.Bytes(), []byte("File size limit exceeded")) ||
			bytes.Contains(stderr.Bytes(), []byte("exceeds specified max pixel count")) {
			return nil, processor.Fail(processor.BudgetExceeded, stage, "Media exceeded the file size or decoded pixel budget.")
		}
		return nil, processor.Fail(code, stage, "Native media validation or processing failed.")
	}
	return stdout.Bytes(), nil
}

func movInput(maxPixels int) []string {
	return []string{"-f", "mov", "-enable_drefs", "0", "-max_pixels", strconv.Itoa(maxPixels)}
}
func outputSize(file string, limit int64, stage string, code processor.Code) (int64, error) {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return 0, processor.Fail(code, stage, "Expected a nonempty media output.")
	}
	if info.Size() >= limit {
		return 0, processor.Fail(processor.BudgetExceeded, stage, "Media output reached the byte budget.")
	}
	return info.Size(), nil
}

func ffmpeg(ctx context.Context, source, stage string, code processor.Code, maxBytes int64, input, output []string) error {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-xerror", "-y",
		"-filter_threads", "2", "-protocol_whitelist", "file", "-threads", "2", "-max_pixels", strconv.Itoa(maxImagePixels),
		"-max_alloc", "268435456"}
	args = append(args, input...)
	args = append(args, "-i", source)
	args = append(args, output...)
	_, err := run(ctx, filepath.Dir(source), stage, code, maxBytes, "/usr/bin/ffmpeg", args...)
	return err
}
