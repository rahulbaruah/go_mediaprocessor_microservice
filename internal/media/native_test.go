package media

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go_mediaprocessor_microservice/internal/processor"
	"golang.org/x/image/bmp"
	"golang.org/x/image/webp"
)

func native(t *testing.T) {
	t.Helper()
	if os.Getenv("MEDIA_NATIVE_TEST") != "1" {
		t.Skip("set MEDIA_NATIVE_TEST=1 or build the Docker verify target")
	}
}

func ffmpegFixture(t *testing.T, args ...string) {
	t.Helper()
	args = append([]string{"-v", "error", "-nostdin", "-y", "-filter_threads", "2"}, args...)
	if output, err := exec.Command("/usr/bin/ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("create fixture: %v: %s", err, output)
	}
}

func TestNativeVideoProfiles(t *testing.T) {
	native(t)
	tests := []struct {
		name, input, filter string
		audio, rotated      bool
		width, height       int
	}{
		{name: "4k and AAC", input: "color=red:s=3840x2160:r=12:d=0.25", audio: true, width: 1920, height: 1080},
		{name: "small and silent", input: "color=red:s=640x360:r=10:d=0.5", width: 640, height: 360},
		{name: "portrait and odd", input: "testsrc=s=361x641:r=10:d=0.5", width: 360, height: 640},
		{name: "rotated", input: "color=red:s=640x360:r=10:d=0.5", rotated: true, width: 360, height: 640},
		{name: "anamorphic", input: "color=red:s=720x576:r=10:d=0.5", filter: "setsar=16/15", width: 720, height: 540},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "source.mp4")
			args := []string{"-f", "lavfi", "-i", tt.input}
			if tt.audio {
				args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:duration=0.25", "-c:a", "aac")
			}
			if tt.filter != "" {
				args = append(args, "-vf", tt.filter)
			}
			ffmpegFixture(t, append(args, "-c:v", "libx264", "-threads:v", "2", "-preset", "ultrafast", source)...)
			if tt.rotated {
				rotated := filepath.Join(dir, "rotated.mp4")
				ffmpegFixture(t, "-display_rotation", "90", "-i", source, "-c", "copy", rotated)
				source = rotated
			}
			asset, poster, err := (Tools{}).Video(t.Context(), source, dir, true)
			if err != nil {
				t.Fatalf("process video: %+v", err)
			}
			if asset.Width != tt.width || asset.Height != tt.height || asset.Bytes <= 0 || !decodableJPEG(poster) {
				t.Fatalf("wrong output: %+v, poster %q", asset, poster)
			}
			video := filepath.Join(dir, "video.mp4")
			p, err := probe(t.Context(), video, "verify", processor.EncodeFailed)
			if err != nil {
				t.Fatal(err)
			}
			v, a := p.tracks()
			if v == nil || v.Codec != "h264" || v.SAR != "1:1" || (a != nil) != tt.audio || a != nil && a.Codec != "aac" || !fastStart(video, asset.Bytes) {
				t.Fatalf("wrong output tracks or layout: %+v", p)
			}
		})
	}
}

func TestNativePosterSelection(t *testing.T) {
	native(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "source.mp4")
	ffmpegFixture(t, "-f", "lavfi", "-i", "color=red:s=64x64:r=10:d=1",
		"-f", "lavfi", "-i", "color=blue:s=64x64:r=10:d=1", "-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0",
		"-c:v", "libx264", "-threads", "2", source)
	short := filepath.Join(dir, "short.mp4")
	ffmpegFixture(t, "-i", source, "-t", "0.5", "-c", "copy", short)
	for _, tt := range []struct {
		name, input string
		seek        float64
		wantBlue    bool
	}{{"one second", source, 2, true}, {"short clip", short, 0.5, false}, {"empty seek retries first frame", short, 2, false}} {
		t.Run(tt.name, func(t *testing.T) {
			poster, err := extractPoster(t.Context(), tt.input, dir, 0, tt.seek)
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(poster)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			img, err := jpeg.Decode(file)
			if err != nil {
				t.Fatal(err)
			}
			r, _, b, _ := img.At(20, 20).RGBA()
			if (b > r) != tt.wantBlue {
				t.Fatalf("wrong screenshot color: r=%d b=%d", r, b)
			}
		})
	}
}

func TestNativeImages(t *testing.T) {
	native(t)
	rgba := image.NewNRGBA(image.Rect(0, 0, 600, 900))
	rgba.SetNRGBA(300, 450, color.NRGBA{255, 0, 0, 170})
	tests := []struct {
		name           string
		width, height  int
		product, alpha bool
		write          func(*os.File) error
	}{
		{"source.png", 600, 900, true, true, func(f *os.File) error { return png.Encode(f, rgba) }},
		{"source.bmp", 600, 900, true, false, func(f *os.File) error { return bmp.Encode(f, rgba) }},
		{"small.gif", 40, 80, false, false, func(f *os.File) error {
			first := image.NewPaletted(image.Rect(0, 0, 40, 80), color.Palette{color.RGBA{R: 255, A: 255}})
			second := image.NewPaletted(first.Bounds(), color.Palette{color.RGBA{B: 255, A: 255}})
			return gif.EncodeAll(f, &gif.GIF{Image: []*image.Paletted{first, second}, Delay: []int{20, 20}})
		}},
		{"rotated.jpg", 900, 600, true, false, func(f *os.File) error {
			if err := jpeg.Encode(f, rgba, nil); err != nil {
				return err
			}
			raw, err := os.ReadFile(f.Name())
			if err != nil {
				return err
			}
			// A JPEG APP1 EXIF orientation=6 rotates the image 90 degrees.
			exif, err := hex.DecodeString("ffe1002245786966000049492a0008000000010012010300010000000600000000000000")
			if err != nil {
				return err
			}
			_, err = f.WriteAt(append(append(append([]byte{}, raw[:2]...), exif...), raw[2:]...), 0)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, tt.name)
			file, err := os.Create(source)
			if err != nil {
				t.Fatal(err)
			}
			writeErr := tt.write(file)
			if closeErr := file.Close(); writeErr != nil || closeErr != nil {
				t.Fatalf("create fixture: %v %v", writeErr, closeErr)
			}
			assets, err := (Tools{}).Images(t.Context(), source, dir, tt.product)
			if err != nil {
				t.Fatalf("process image: %+v", err)
			}
			if len(assets) != 8 || assets["full"].Width != tt.width || assets["full"].Height != tt.height {
				t.Fatalf("wrong size map: %+v", assets)
			}
			for _, size := range processor.Sizes() {
				want := tt.width
				if size.Width > 0 {
					want = min(want, size.Width)
				}
				a := assets[size.Label]
				if a.Width != want || a.ScreenSize != size.Label || a.MIMEType != "image/webp" || a.Bytes <= 0 {
					t.Fatalf("%s: wrong output %+v", size.Label, a)
				}
				output := filepath.Join(dir, size.Label+".webp")
				info, err := run(t.Context(), dir, "verify", processor.EncodeFailed, 0, "/usr/bin/vipsheader", "-a", output)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(info), "exif-data:") || strings.Contains(string(info), "orientation:") {
					t.Fatalf("unexpected retained EXIF in %s", size.Label)
				}
				f, err := os.Open(output)
				if err != nil {
					t.Fatal(err)
				}
				img, decodeErr := webp.Decode(f)
				f.Close()
				if decodeErr != nil {
					t.Fatal(decodeErr)
				}
				r, _, b, alpha := img.At(0, 0).RGBA()
				if tt.alpha && alpha != 0 || tt.name == "small.gif" && r <= b {
					t.Fatalf("wrong alpha or GIF frame in %s: r=%d b=%d a=%d", size.Label, r, b, alpha)
				}
			}
		})
	}
}

func TestNativeMediaFailures(t *testing.T) {
	native(t)
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.png")
	if err := os.WriteFile(bad, []byte("not an image"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Tools{}).Images(t.Context(), bad, dir, true); failureCode(err) != processor.Unsupported {
		t.Fatalf("invalid image: %v", err)
	}
	good := filepath.Join(dir, "legitimate.png")
	file, err := os.Create(good)
	if err != nil {
		t.Fatal(err)
	}
	writeErr := png.Encode(file, image.NewNRGBA(image.Rect(0, 0, 600, 400)))
	if closeErr := file.Close(); writeErr != nil || closeErr != nil {
		t.Fatalf("create fixture: %v %v", writeErr, closeErr)
	}
	data, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, data[:len(data)/2], 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Tools{}).Images(t.Context(), bad, dir, true); failureCode(err) != processor.InvalidMedia {
		t.Fatalf("truncated image: %v", err)
	}
	if err := os.WriteFile(bad+".bmp", oversizedBMPHeader(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Tools{}).Images(t.Context(), bad+".bmp", dir, true); failureCode(err) != processor.BudgetExceeded {
		t.Fatalf("oversized BMP header: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := (Tools{}).Video(ctx, bad, dir, false); failureCode(err) != processor.BudgetExceeded {
		t.Fatalf("cancelled media tool: %v", err)
	}
}

func oversizedBMPHeader() []byte {
	header := make([]byte, 54)
	copy(header, "BM")
	binary.LittleEndian.PutUint32(header[14:18], 40)
	binary.LittleEndian.PutUint32(header[18:22], 10_000)
	binary.LittleEndian.PutUint32(header[22:26], 10_000)
	return header
}

func failureCode(err error) processor.Code {
	var failure *processor.Failure
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ""
}
