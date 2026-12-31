package storage

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"go_mediaprocessor_microservice/internal/media"
	"go_mediaprocessor_microservice/internal/processor"
	"golang.org/x/image/webp"
)

func TestNativeImageReplayThroughS3SDK(t *testing.T) {
	if os.Getenv("MEDIA_NATIVE_TEST") != "1" {
		t.Skip("set MEDIA_NATIVE_TEST=1 or build the Docker verify target")
	}
	const job = "f174af18-261c-4c54-9413-b56e612803ac"
	const staging = "staging/products/42/" + job + "/source.png"
	var fixture bytes.Buffer
	if err := png.Encode(&fixture, image.NewNRGBA(image.Rect(0, 0, 600, 300))); err != nil {
		t.Fatal(err)
	}
	type output struct {
		headers http.Header
		body    []byte
	}
	var mu sync.Mutex
	objects := map[string]output{}
	failOnce := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/inputs/"+staging && r.URL.Query().Get("versionId") == "image-version":
			w.Header().Set("x-amz-version-id", "image-version")
			w.Header().Set("Content-Length", strconv.Itoa(fixture.Len()))
			_, _ = w.Write(fixture.Bytes())
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/outputs/") && r.Header.Get("If-None-Match") == "*":
			if _, exists := objects[r.URL.Path]; exists {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			if failOnce && len(objects) == 3 {
				failOnce = false
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			objects[r.URL.Path] = output{r.Header.Clone(), body}
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodHead:
			object, exists := objects[r.URL.Path]
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			for name, values := range object.headers {
				if strings.HasPrefix(strings.ToLower(name), "x-amz-meta-") {
					w.Header()[name] = values
				}
			}
			w.Header().Set("Content-Type", object.headers.Get("Content-Type"))
			w.Header().Set("Content-Length", strconv.Itoa(len(object.body)))
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	sdk := s3.New(s3.Options{
		Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("local", "local", ""),
		BaseEndpoint: &server.URL, UsePathStyle: true, Retryer: aws.NopRetryer{},
	})
	handler := processor.Handler{
		Storage: S3{Client: sdk, InputBucket: "inputs", OutputBucket: "outputs"},
		Media:   media.Tools{},
		Logger:  slog.New(slog.NewJSONHandler(io.Discard, nil)),
	}
	variant := int64(9)
	raw, err := json.Marshal(processor.Request{
		SchemaVersion: 1, JobID: job, ProductID: 42, VariantID: &variant, Operation: processor.ProductImage,
		Source: processor.Object{Key: staging, VersionID: "image-version"},
	})
	if err != nil {
		t.Fatal(err)
	}
	failed, err := handler.Handle(t.Context(), raw)
	if err != nil || failed.Success || failed.Result != nil || failed.Error == nil || !failed.Error.Retryable {
		t.Fatalf("interrupted upload did not produce a retryable failure: %+v, %v", failed, err)
	}
	complete, err := handler.Handle(t.Context(), raw)
	if err != nil || !complete.Success || complete.Result == nil {
		t.Fatalf("replayed job did not succeed: %+v, %v", complete, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(objects) != 8 || len(complete.Result.Images) != 8 {
		t.Fatalf("want 8 stored assets and manifest entries, got %d and %d", len(objects), len(complete.Result.Images))
	}
	for _, size := range processor.Sizes() {
		key := "public/products/42/variants/9/image/" + size.Label + "/" + job + ".webp"
		asset := complete.Result.Images[size.Label]
		object := objects["/outputs/"+key]
		image, err := webp.Decode(bytes.NewReader(object.body))
		if err != nil {
			t.Fatalf("%s is not decodable: %v", key, err)
		}
		if asset.Path != key || asset.Bytes != int64(len(object.body)) || asset.Width != image.Bounds().Dx() ||
			asset.Height != image.Bounds().Dy() || asset.MIMEType != object.headers.Get("Content-Type") {
			t.Fatalf("manifest and uploaded file differ: %+v", asset)
		}
	}
}
