package processor

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
)

const (
	ProductVideo       = "product_video"
	ProductImage       = "product_image"
	ProductVideoPoster = "product_video_poster"
	SchemaVersion      = 1
	ProfileVersion     = "media-v1"
	MiB                = 1024 * 1024
	ImageInputLimit    = 100 * MiB
	VideoInputLimit    = 200 * MiB
)

type Object struct {
	Key       string `json:"key"`
	VersionID string `json:"versionId"`
}

type Request struct {
	SchemaVersion int     `json:"schemaVersion"`
	JobID         string  `json:"jobId"`
	Operation     string  `json:"operation"`
	ProductID     int64   `json:"productId"`
	VariantID     *int64  `json:"variantId,omitempty"`
	Source        Object  `json:"source"`
	Poster        *Object `json:"poster,omitempty"`
}

type Asset struct {
	Path       string `json:"path"`
	ScreenSize string `json:"screenSize"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	MIMEType   string `json:"mimeType"`
	Bytes      int64  `json:"bytes"`
}

type Result struct {
	Video        *Asset           `json:"video,omitempty"`
	Images       map[string]Asset `json:"images,omitempty"`
	Posters      map[string]Asset `json:"posters,omitempty"`
	PosterSource string           `json:"posterSource,omitempty"`
}

type Response struct {
	SchemaVersion int      `json:"schemaVersion"`
	JobID         string   `json:"jobId,omitempty"`
	Operation     string   `json:"operation,omitempty"`
	Success       bool     `json:"success"`
	Result        *Result  `json:"result,omitempty"`
	Error         *Failure `json:"error,omitempty"`
}

type Size struct {
	Label string
	Width int // Zero means native width.
}

func Sizes() [8]Size {
	return [8]Size{{"xxs", 76}, {"xs", 168}, {"sm", 193}, {"md", 238}, {"lg", 293}, {"xl", 357}, {"xxl", 500}, {"full", 0}}
}

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var versionID = regexp.MustCompile(`^[!-~]+$`)

func knownOperation(s string) bool {
	return s == ProductVideo || s == ProductImage || s == ProductVideoPoster
}

func decodeRequest(raw json.RawMessage) (Request, error) {
	var request Request
	// Check exact field spelling and duplicates before encoding/json can merge them.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := checkObject(decoder, true); err != nil {
		return request, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return request, errors.New("expected exactly one JSON request")
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		return request, err
	}
	return request, request.validate()
}

func checkObject(decoder *json.Decoder, root bool) error {
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return errors.New("expected a JSON object")
	}
	seen := make(map[string]bool)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		name, ok := token.(string)
		if !ok || seen[name] {
			return fmt.Errorf("invalid or duplicate field %q", name)
		}
		seen[name] = true
		if root && (name == "source" || name == "poster") {
			if err := checkObject(decoder, false); err != nil {
				return err
			}
			continue
		}
		allowed := !root && (name == "key" || name == "versionId") ||
			root && (name == "schemaVersion" || name == "jobId" || name == "operation" || name == "productId" || name == "variantId")
		if !allowed {
			return fmt.Errorf("unknown field %q", name)
		}
		value, err := decoder.Token()
		switch value.(type) {
		case string, float64:
			if err == nil {
				continue
			}
		}
		return fmt.Errorf("invalid value for %q", name)
	}
	_, err := decoder.Token()
	return err
}

func (r Request) validate() error {
	if r.SchemaVersion != SchemaVersion || !uuid.MatchString(r.JobID) || !knownOperation(r.Operation) || r.ProductID <= 0 {
		return errors.New("invalid schema version, job ID, operation or product ID")
	}
	if r.VariantID != nil && (r.Operation != ProductImage || *r.VariantID <= 0) {
		return errors.New("invalid variant ID for operation")
	}
	prefix := fmt.Sprintf("staging/products/%d/%s/", r.ProductID, r.JobID)
	if !validObject(r.Source, prefix+"source", r.Operation) {
		return errors.New("invalid source key, extension or version")
	}
	if r.Poster != nil && (r.Operation != ProductVideo || !validObject(*r.Poster, prefix+"poster", ProductVideoPoster)) {
		return errors.New("invalid poster key, extension or version for operation")
	}
	return nil
}

func validObject(object Object, stem, operation string) bool {
	if object.VersionID == "null" || len(object.VersionID) > 1024 || !versionID.MatchString(object.VersionID) {
		return false
	}
	ext := path.Ext(object.Key)
	if object.Key != stem+ext {
		return false
	}
	ext = strings.ToLower(ext)
	if operation == ProductVideo {
		return ext == ".mp4"
	}
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp":
		return true
	case ".webp":
		return operation == ProductVideoPoster
	default:
		return false
	}
}

func (r Request) fingerprint() (string, error) {
	normalized, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte(ProfileVersion+"\n"), normalized...))), nil
}

func (r Request) videoKey() string {
	return fmt.Sprintf("public/products/%d/video/xl/%s.mp4", r.ProductID, r.JobID)
}

func (r Request) imageKey(label string) string {
	switch {
	case r.Operation != ProductImage:
		return fmt.Sprintf("public/products/%d/video/%s/video_poster/%s.webp", r.ProductID, label, r.JobID)
	case r.VariantID != nil:
		return fmt.Sprintf("public/products/%d/variants/%d/image/%s/%s.webp", r.ProductID, *r.VariantID, label, r.JobID)
	default:
		return fmt.Sprintf("public/products/%d/image/%s/%s.webp", r.ProductID, label, r.JobID)
	}
}
