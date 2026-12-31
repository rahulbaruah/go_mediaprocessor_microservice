package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"go_mediaprocessor_microservice/internal/media"
	"go_mediaprocessor_microservice/internal/processor"
	"go_mediaprocessor_microservice/internal/storage"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	input, output := os.Getenv("INPUT_BUCKET"), os.Getenv("OUTPUT_BUCKET")
	if input == "" || output == "" {
		logger.Error("INPUT_BUCKET and OUTPUT_BUCKET must be set")
		os.Exit(1)
	}
	cfg, err := config.LoadDefaultConfig(context.Background(), config.WithRetryMaxAttempts(2))
	if err != nil || cfg.Region == "" {
		logger.Error("could not load AWS configuration; check the default config and region")
		os.Exit(1)
	}
	handler := processor.Handler{
		Storage: storage.S3{Client: s3.NewFromConfig(cfg), InputBucket: input, OutputBucket: output, KMSKeyID: os.Getenv("OUTPUT_KMS_KEY_ID")},
		Media:   media.Tools{},
		Logger:  logger,
	}
	lambda.Start(handler.Handle)
}
