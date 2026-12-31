package storage

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"go_mediaprocessor_microservice/internal/processor"
)

type s3TestClient struct {
	get func(*s3.GetObjectInput) (*s3.GetObjectOutput, error)

	mu       sync.Mutex
	objects  map[string]*s3.HeadObjectOutput
	putCalls int
	raceCode string
}

func (c *s3TestClient) GetObject(_ context.Context, input *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	return c.get(input)
}

func (c *s3TestClient) PutObject(_ context.Context, input *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putCalls++
	if aws.ToString(input.IfNoneMatch) != "*" {
		return nil, &smithy.GenericAPIError{Code: "InvalidRequest"}
	}
	key := aws.ToString(input.Key)
	if c.objects[key] != nil {
		code := c.raceCode
		if code == "" {
			code = "PreconditionFailed"
		}
		return nil, &smithy.GenericAPIError{Code: code}
	}
	n, err := io.Copy(io.Discard, input.Body)
	if err != nil {
		return nil, err
	}
	c.objects[key] = &s3.HeadObjectOutput{
		ContentLength: &n, ContentType: input.ContentType, Metadata: maps.Clone(input.Metadata),
	}
	return &s3.PutObjectOutput{}, nil
}

func (c *s3TestClient) HeadObject(_ context.Context, input *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	output := c.objects[aws.ToString(input.Key)]
	if output == nil {
		return nil, &smithy.GenericAPIError{Code: "NotFound"}
	}
	return output, nil
}

func TestDownloadVersionAndByteLimits(t *testing.T) {
	for _, tt := range []struct {
		name, version, body, apiError string
		length                        int64
		code                          processor.Code
	}{
		{name: "exact cap", version: "v1", length: 4, body: "0123"},
		{name: "incorrect version", version: "other", length: 4, body: "0123", code: processor.InputNotFound},
		{name: "oversized metadata", version: "v1", length: 5, body: "01234", code: processor.BudgetExceeded},
		{name: "oversized transfer", version: "v1", length: 4, body: "01234", code: processor.BudgetExceeded},
		{name: "short transfer", version: "v1", length: 4, body: "012", code: processor.StorageBusy},
		{name: "missing version", apiError: "NoSuchVersion", code: processor.InputNotFound},
		{name: "denied", apiError: "AccessDenied", code: processor.StorageDenied},
		{name: "throttled", apiError: "SlowDown", code: processor.StorageBusy},
		{name: "missing bucket", apiError: "NoSuchBucket", code: processor.StorageFailed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &s3TestClient{get: func(input *s3.GetObjectInput) (*s3.GetObjectOutput, error) {
				if aws.ToString(input.VersionId) != "v1" || aws.ToString(input.Bucket) != "inputs" || aws.ToString(input.Key) != "staging/source" {
					t.Fatalf("read was not pinned to the intended staging version: %+v", input)
				}
				if tt.apiError != "" {
					return nil, &smithy.GenericAPIError{Code: tt.apiError}
				}
				return &s3.GetObjectOutput{VersionId: &tt.version, ContentLength: &tt.length, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
			}}
			s := S3{Client: client, InputBucket: "inputs"}
			destination := filepath.Join(t.TempDir(), "source")
			n, err := s.Download(t.Context(), processor.Object{Key: "staging/source", VersionID: "v1"}, destination, 4)
			checkCode(t, err, tt.code)
			if tt.code == "" {
				data, err := os.ReadFile(destination)
				if err != nil || n != 4 || string(data) != "0123" {
					t.Fatalf("bad local transfer: %q, n=%d, err=%v", data, n, err)
				}
			}
		})
	}
}

func TestPublishConcurrentRetryAndConflict(t *testing.T) {
	file := filepath.Join(t.TempDir(), "asset")
	if err := os.WriteFile(file, []byte("media"), 0600); err != nil {
		t.Fatal(err)
	}
	client := &s3TestClient{objects: map[string]*s3.HeadObjectOutput{}, raceCode: "ConditionalRequestConflict"}
	s := S3{Client: client, OutputBucket: "outputs"}
	a := processor.Asset{Path: "public/products/42/image/full/job.webp", ScreenSize: "full", Width: 600, Height: 400, MIMEType: "image/webp", Bytes: 5}
	var writers sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		writers.Go(func() { errs <- s.Publish(t.Context(), a, file, "job-a") })
	}
	writers.Wait()
	for range 2 {
		checkCode(t, <-errs, "")
	}
	checkCode(t, s.Publish(t.Context(), a, file, "job-b"), processor.OutputConflict)
	a.Width++
	checkCode(t, s.Publish(t.Context(), a, file, "job-a"), processor.OutputConflict)
	a.Width--
	a.MIMEType = "video/mp4"
	checkCode(t, s.Publish(t.Context(), a, file, "job-a"), processor.OutputConflict)
	a.MIMEType = "image/webp"
	client.raceCode = ""
	checkCode(t, s.Publish(t.Context(), a, file, "job-a"), "")
	if len(client.objects) != 1 || client.objects[a.Path].Metadata["fingerprint"] != "job-a" {
		t.Fatal("conditional publication overwrote the winner")
	}
}

func checkCode(t *testing.T, err error, code processor.Code) {
	t.Helper()
	if err == nil && code == "" {
		return
	}
	var failure *processor.Failure
	if !errors.As(err, &failure) || failure.Code != code || failure.Retryable != (code == processor.StorageBusy) {
		t.Fatalf("expected %q; got %v", code, err)
	}
}
