package processor

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/aws/aws-lambda-go/lambdacontext"
)

const (
	reportMargin  = 10 * time.Second
	uploadReserve = 45 * time.Second
)

type Storage interface {
	Download(context.Context, Object, string, int64) (int64, error)
	Publish(context.Context, Asset, string, string) error
}

type Media interface {
	Video(ctx context.Context, source, directory string, generatePoster bool) (video Asset, posterPath string, err error)
	Images(ctx context.Context, source, directory string, productImage bool) (map[string]Asset, error)
}

type Handler struct {
	Storage Storage
	Media   Media
	Logger  *slog.Logger
}

func (h Handler) Handle(ctx context.Context, raw json.RawMessage) (Response, error) {
	started := time.Now()
	req, err := decodeRequest(raw)
	result := Response{SchemaVersion: SchemaVersion}
	if uuid.MatchString(req.JobID) {
		result.JobID = req.JobID
	}
	if knownOperation(req.Operation) {
		result.Operation = req.Operation
	}
	log := h.Logger.With("job_id", result.JobID, "operation", result.Operation)
	if invocation, ok := lambdacontext.FromContext(ctx); ok {
		log = log.With("aws_request_id", invocation.AwsRequestID)
	}
	if err != nil {
		result.Error = Fail(InvalidRequest, "validate", "Request does not match the v1 contract.")
	} else {
		result.Result, err = h.process(ctx, req, log)
		if err != nil && !errors.As(err, &result.Error) {
			result.Error = Fail(InternalError, "process", "An unexpected processing error occurred.")
		}
	}
	elapsed := time.Since(started).Milliseconds()
	if result.Error != nil {
		log.Warn("media job failed", "stage", result.Error.Stage, "code", result.Error.Code,
			"retryable", result.Error.Retryable, "elapsed_ms", elapsed)
		return result, nil
	}
	result.Success = true
	log.Info("media job completed", "stage", "complete", "elapsed_ms", elapsed)
	return result, nil
}

func (h Handler) process(ctx context.Context, req Request, log *slog.Logger) (*Result, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(900 * time.Second)
	}
	ctx, cancel := context.WithDeadline(ctx, deadline.Add(-reportMargin))
	defer cancel()
	mediaCtx, stopMedia := context.WithDeadline(ctx, deadline.Add(-reportMargin-uploadReserve))
	defer stopMedia()
	if mediaCtx.Err() != nil {
		return nil, Fail(BudgetExceeded, "prepare", "Not enough invocation time remains for processing and uploads.")
	}
	directory, err := os.MkdirTemp("/tmp", "product-media-")
	if err != nil {
		return nil, Fail(InternalError, "prepare", "Cannot create the invocation directory.")
	}
	defer func() {
		if err := os.RemoveAll(directory); err != nil {
			log.Warn("cannot remove invocation directory", "stage", "cleanup", "code", InternalError)
		}
	}()
	if err := checkSpace(directory, req.Operation == ProductVideo); err != nil {
		return nil, err
	}
	sourceLimit := int64(ImageInputLimit)
	if req.Operation == ProductVideo {
		sourceLimit = VideoInputLimit
	}
	source := localInput(directory, "source", req.Source)
	if err := h.download(mediaCtx, req.Source, source, sourceLimit, log); err != nil {
		return nil, err
	}
	poster := source
	if req.Poster != nil {
		poster = localInput(directory, "poster", *req.Poster)
		if err := h.download(mediaCtx, *req.Poster, poster, ImageInputLimit, log); err != nil {
			return nil, err
		}
	}
	result := &Result{}
	var video Asset
	if req.Operation == ProductVideo {
		generate := req.Poster == nil
		var generated string
		video, generated, err = h.Media.Video(mediaCtx, source, directory, generate)
		if err != nil {
			return nil, err
		}
		if generate {
			poster = generated
			result.PosterSource = "generated"
		}
	}
	images, err := h.Media.Images(mediaCtx, poster, directory, req.Operation == ProductImage)
	if err != nil {
		return nil, err
	}
	if err := mediaCtx.Err(); err != nil {
		return nil, Fail(BudgetExceeded, "encode", "The media processing deadline was exceeded.")
	}
	stopMedia()
	fingerprint, err := req.fingerprint()
	if err != nil {
		return nil, err
	}
	if req.Operation == ProductVideo {
		video.Path = req.videoKey()
		if err := h.publish(ctx, video, filepath.Join(directory, "video.mp4"), fingerprint, log); err != nil {
			return nil, err
		}
		result.Video = &video
	}
	for _, size := range Sizes() {
		asset := images[size.Label]
		asset.Path = req.imageKey(size.Label)
		if err := h.publish(ctx, asset, filepath.Join(directory, size.Label+".webp"), fingerprint, log); err != nil {
			return nil, err
		}
		images[size.Label] = asset
	}
	if req.Operation == ProductImage {
		result.Images = images
	} else {
		result.Posters = images
		if result.PosterSource == "" {
			result.PosterSource = "custom"
		}
	}
	return result, nil
}

func localInput(directory, stem string, object Object) string {
	return filepath.Join(directory, stem+strings.ToLower(path.Ext(object.Key)))
}

func (h Handler) download(ctx context.Context, object Object, local string, limit int64, log *slog.Logger) error {
	start := time.Now()
	n, err := h.Storage.Download(ctx, object, local, limit)
	if err == nil {
		log.Info("staging input downloaded", "stage", "download", "input_bytes", n, "elapsed_ms", time.Since(start).Milliseconds())
	}
	return err
}

func (h Handler) publish(ctx context.Context, asset Asset, local, fingerprint string, log *slog.Logger) error {
	if asset.Bytes <= 0 || asset.Width <= 0 || asset.Height <= 0 {
		return Fail(InternalError, "upload", "Media pipeline did not produce the required output.")
	}
	start := time.Now()
	if err := h.Storage.Publish(ctx, asset, local, fingerprint); err != nil {
		return err
	}
	log.Info("output verified", "stage", "upload", "screen_size", asset.ScreenSize, "mime_type", asset.MIMEType,
		"output_bytes", asset.Bytes, "width", asset.Width, "height", asset.Height, "elapsed_ms", time.Since(start).Milliseconds())
	return nil
}

func checkSpace(directory string, video bool) error {
	var stats syscall.Statfs_t
	if err := syscall.Statfs(directory, &stats); err != nil {
		return Fail(InternalError, "prepare", "Cannot check temporary storage capacity.")
	}
	// Include input, BMP intermediate, eight WebPs, Vips spill space and headroom.
	required := uint64(800 * MiB)
	if video {
		required += 500 * MiB
	}
	if uint64(stats.Bsize)*stats.Bavail < required {
		return Fail(BudgetExceeded, "prepare", "Insufficient temporary storage for this operation.")
	}
	return nil
}
