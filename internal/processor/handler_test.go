package processor

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

type fixture struct {
	Name    string          `json:"name"`
	Valid   bool            `json:"valid"`
	Payload json.RawMessage `json:"payload"`
}

func contractDir(t *testing.T) string {
	t.Helper()
	for _, directory := range []string{"contracts/v1", "../../contracts/v1"} {
		if _, err := os.Stat(filepath.Join(directory, "requests.json")); err == nil {
			return directory
		}
	}
	t.Fatal("contracts/v1 fixtures not found")
	return ""
}

func fixtures(t *testing.T, name string) []fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(contractDir(t), name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []fixture
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func schema(t *testing.T, name string) *jsonschema.Schema {
	t.Helper()
	compiler := jsonschema.NewCompiler()
	s, err := compiler.Compile(filepath.Join(contractDir(t), name+".schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestContractFixtures(t *testing.T) {
	for _, name := range []string{"request", "response"} {
		s := schema(t, name)
		for _, fixture := range fixtures(t, name+"s") {
			t.Run(fixture.Name, func(t *testing.T) {
				var value any
				if err := json.Unmarshal(fixture.Payload, &value); err != nil {
					t.Fatal(err)
				}
				if err := s.Validate(value); (err == nil) != fixture.Valid {
					t.Fatalf("schema validation = %v; want valid %t", err, fixture.Valid)
				}
				if name == "request" {
					if _, err := decodeRequest(fixture.Payload); (err == nil) != fixture.Valid {
						t.Fatalf("request parsing = %v; want valid %t", err, fixture.Valid)
					}
				}
			})
		}
	}
}

func TestRejectInvalidRequestFields(t *testing.T) {
	request := string(fixtures(t, "requests")[2].Payload)
	tests := map[string]string{
		"wrong casing":    strings.Replace(request, `"productId"`, `"ProductId"`, 1),
		"duplicate field": strings.Replace(request, `"productId": 42`, `"productId": 23, "productId": 42`, 1),
		"wrong product":   strings.Replace(request, "/42/", "/420/", 1),
		"extra segment":   strings.Replace(request, "/source.", "/more/source.", 1),
		"null variant":    strings.Replace(request, `"variantId": 9`, `"variantId": null`, 1),
		"unknown object":  strings.Replace(request, `"versionId":`, `"output": "custom", "versionId":`, 1),
		"null object":     `{"schemaVersion":1,"source":null}`,
	}
	for name, payload := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeRequest(json.RawMessage(payload)); err == nil {
				t.Fatal("invalid request was accepted")
			}
		})
	}
}

type fakeStorage struct {
	downloads   []Object
	paths       []string
	fingerprint string
	failAfter   int
}

func (s *fakeStorage) Download(_ context.Context, object Object, _ string, _ int64) (int64, error) {
	s.downloads = append(s.downloads, object)
	return 100, nil
}

func (s *fakeStorage) Publish(_ context.Context, asset Asset, _, fingerprint string) error {
	if s.failAfter > 0 && len(s.paths) == s.failAfter {
		return Fail(StorageBusy, "upload", "Test interrupted the upload.")
	}
	if s.fingerprint != "" && s.fingerprint != fingerprint {
		return Fail(OutputConflict, "upload", "Changed job fingerprint.")
	}
	s.fingerprint = fingerprint
	s.paths = append(s.paths, asset.Path)
	return nil
}

type fakeMedia struct {
	generate bool
	image    string
	invalid  bool
}

func (m *fakeMedia) Video(_ context.Context, _, dir string, generate bool) (Asset, string, error) {
	m.generate = generate
	return Asset{ScreenSize: "xl", MIMEType: "video/mp4", Width: 640, Height: 360, Bytes: 100}, filepath.Join(dir, "frame.jpg"), nil
}

func (m *fakeMedia) Images(_ context.Context, source, _ string, _ bool) (map[string]Asset, error) {
	m.image = filepath.Base(source)
	if m.invalid {
		return nil, Fail(InvalidMedia, "image", "Invalid custom poster.")
	}
	images := make(map[string]Asset)
	for _, size := range Sizes() {
		images[size.Label] = Asset{ScreenSize: size.Label, MIMEType: "image/webp", Width: 40, Height: 40, Bytes: 50}
	}
	return images, nil
}

func TestHandlerWorkflows(t *testing.T) {
	requests := fixtures(t, "requests")
	responseSchema := schema(t, "response")
	for _, tt := range []struct {
		request   fixture
		name      string
		suffix    string
		input     string
		outputs   int
		downloads int
		generate  bool
	}{
		{requests[0], "custom video", "/video/full/video_poster/", "poster.jpg", 9, 2, false},
		{requests[1], "generated video", "/video/full/video_poster/", "frame.jpg", 9, 1, true},
		{requests[2], "variant image", "/variants/9/image/full/", "source.png", 8, 1, false},
		{requests[3], "poster only", "/video/full/video_poster/", "source.webp", 8, 1, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, m := &fakeStorage{}, &fakeMedia{}
			h := Handler{s, m, slog.New(slog.NewJSONHandler(io.Discard, nil))}
			got, err := h.Handle(t.Context(), tt.request.Payload)
			if err != nil || !got.Success || len(s.paths) != tt.outputs || len(s.downloads) != tt.downloads || m.image != tt.input || m.generate != tt.generate {
				t.Fatalf("unexpected result %+v (error %v), downloads %v, paths %v, media %+v", got, err, s.downloads, s.paths, m)
			}
			if !strings.HasSuffix(s.paths[tt.outputs-1], tt.suffix+got.JobID+".webp") {
				t.Fatalf("unexpected final output key: %s", s.paths[tt.outputs-1])
			}
			if tt.outputs == 9 && s.paths[0] != "public/products/42/video/xl/"+got.JobID+".mp4" {
				t.Fatalf("unexpected video key: %s", s.paths[0])
			}
			wire, _ := json.Marshal(got)
			var value any
			if err := json.Unmarshal(wire, &value); err != nil {
				t.Fatal(err)
			}
			if err := responseSchema.Validate(value); err != nil {
				t.Fatalf("handler response violates the schema: %v", err)
			}
		})
	}
}

func TestHandlerFailuresAndRetry(t *testing.T) {
	req := fixtures(t, "requests")[0].Payload
	s, m := &fakeStorage{}, &fakeMedia{invalid: true}
	h := Handler{s, m, slog.New(slog.NewJSONHandler(io.Discard, nil))}
	check := func(ctx context.Context, code Code) {
		t.Helper()
		got, err := h.Handle(ctx, req)
		if err != nil || got.Success || got.Result != nil || got.Error == nil || got.Error.Code != code || got.Error.Retryable != (code == StorageBusy) {
			t.Fatalf("expected failure %s, got %+v: %v", code, got, err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	check(ctx, BudgetExceeded)
	if len(s.downloads) != 0 {
		t.Fatal("download started without processing time")
	}
	check(t.Context(), InvalidMedia)
	if len(s.paths) != 0 || m.generate {
		t.Fatal("invalid custom poster must not generate a fallback or publish outputs")
	}
	m.invalid, s.failAfter = false, 3
	check(t.Context(), StorageBusy)
	fingerprint := s.fingerprint
	s.failAfter = 0
	got, err := h.Handle(t.Context(), req)
	if err != nil || !got.Success || s.fingerprint != fingerprint || len(s.paths) != 12 {
		t.Fatalf("retry failed: %+v %v", got, err)
	}
}
