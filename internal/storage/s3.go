package storage

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"go_mediaprocessor_microservice/internal/processor"
)

type Client interface {
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	HeadObject(context.Context, *s3.HeadObjectInput, ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
}

type S3 struct {
	Client       Client
	InputBucket  string
	OutputBucket string
	KMSKeyID     string
}

func (s S3) Download(ctx context.Context, object processor.Object, destination string, limit int64) (int64, error) {
	const stage = "download"
	input, err := s.Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &s.InputBucket, Key: &object.Key, VersionId: &object.VersionID,
	})
	if err != nil {
		return 0, classify(ctx, stage, err)
	}
	defer input.Body.Close()
	if aws.ToString(input.VersionId) != object.VersionID {
		return 0, processor.Fail(processor.InputNotFound, stage, "S3 did not return the requested staging version.")
	}
	if input.ContentLength == nil || *input.ContentLength <= 0 {
		return 0, processor.Fail(processor.InvalidMedia, stage, "Staging object is empty or has no length.")
	}
	if *input.ContentLength > limit {
		return 0, processor.Fail(processor.BudgetExceeded, stage, "Staging object exceeds the input byte limit.")
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return 0, processor.Fail(processor.InternalError, stage, "Cannot create local staging file.")
	}
	n, copyErr := io.Copy(file, io.LimitReader(input.Body, limit+1))
	closeErr := file.Close()
	if n > limit {
		return 0, processor.Fail(processor.BudgetExceeded, stage, "Transfer exceeds the input byte limit.")
	}
	var local *os.PathError
	if closeErr != nil || errors.As(copyErr, &local) {
		return 0, processor.Fail(processor.InternalError, stage, "Cannot write local staging file.")
	}
	if copyErr != nil {
		return 0, classify(ctx, stage, copyErr)
	}
	if n != *input.ContentLength {
		return 0, processor.Fail(processor.StorageBusy, stage, "Staging transfer length did not match S3 metadata.")
	}
	return n, nil
}

func (s S3) Publish(ctx context.Context, asset processor.Asset, localPath, fingerprint string) error {
	const stage = "upload"
	file, err := os.Open(localPath)
	if err != nil {
		return processor.Fail(processor.InternalError, stage, "Cannot open the local output for upload.")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() != asset.Bytes || asset.Bytes <= 0 {
		return processor.Fail(processor.InternalError, stage, "Local output does not match the measured size.")
	}
	metadata := map[string]string{
		"fingerprint": fingerprint, "width": strconv.Itoa(asset.Width), "height": strconv.Itoa(asset.Height),
		"screen-size": asset.ScreenSize, "bytes": strconv.FormatInt(asset.Bytes, 10),
	}
	input := &s3.PutObjectInput{
		Bucket: &s.OutputBucket, Key: &asset.Path, Body: file, IfNoneMatch: aws.String("*"),
		ContentLength: &asset.Bytes, ContentType: &asset.MIMEType, Metadata: metadata,
	}
	if s.KMSKeyID != "" {
		input.ServerSideEncryption = types.ServerSideEncryptionAwsKms
		input.SSEKMSKeyId = &s.KMSKeyID
	}
	_, err = s.Client.PutObject(ctx, input)
	status := httpStatus(err)
	if err != nil && status != 409 && status != 412 && errorCode(err) != "ConditionalRequestConflict" && errorCode(err) != "PreconditionFailed" {
		return classify(ctx, stage, err)
	}
	// Verify both newly written objects and the winning object of a conditional race.
	head, err := s.Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.OutputBucket, Key: &asset.Path})
	if err != nil {
		if missingObject(err) {
			return processor.Fail(processor.StorageBusy, stage, "Output could not be verified after the conditional write.")
		}
		return classify(ctx, stage, err)
	}
	if aws.ToInt64(head.ContentLength) != asset.Bytes || aws.ToString(head.ContentType) != asset.MIMEType {
		return processor.Fail(processor.OutputConflict, stage, "Existing output has a different type or size.")
	}
	for key, value := range metadata {
		if head.Metadata[key] != value {
			return processor.Fail(processor.OutputConflict, stage, "Existing output metadata does not match this job.")
		}
	}
	return nil
}

func missingObject(err error) bool {
	switch errorCode(err) {
	case "NoSuchKey", "NoSuchVersion", "NotFound":
		return true
	case "NoSuchBucket":
		return false
	}
	return httpStatus(err) == 404
}

func httpStatus(err error) int {
	var response *smithyhttp.ResponseError
	if errors.As(err, &response) {
		return response.HTTPStatusCode()
	}
	return 0
}

func errorCode(err error) string {
	var api smithy.APIError
	if errors.As(err, &api) {
		return api.ErrorCode()
	}
	return ""
}

func classify(ctx context.Context, stage string, err error) error {
	if ctx.Err() != nil {
		return processor.Fail(processor.BudgetExceeded, stage, "The invocation ran out of processing time.")
	}
	if stage == "download" && missingObject(err) {
		return processor.Fail(processor.InputNotFound, stage, "The requested staging object version was not found.")
	}
	status := httpStatus(err)
	switch errorCode(err) {
	case "AccessDenied", "Forbidden", "InvalidAccessKeyId", "SignatureDoesNotMatch", "KMS.AccessDeniedException":
		return processor.Fail(processor.StorageDenied, stage, "S3 or KMS denied access.")
	case "SlowDown", "Throttling", "ThrottlingException", "RequestTimeout", "InternalError", "ServiceUnavailable":
		return processor.Fail(processor.StorageBusy, stage, "S3 is temporarily unavailable.")
	}
	if status == 401 || status == 403 {
		return processor.Fail(processor.StorageDenied, stage, "S3 or KMS denied access.")
	}
	var network net.Error
	if status >= 500 || status == 429 || status == 408 || errors.As(err, &network) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return processor.Fail(processor.StorageBusy, stage, "S3 transfer failed temporarily.")
	}
	return processor.Fail(processor.StorageFailed, stage, "S3 request failed.")
}
