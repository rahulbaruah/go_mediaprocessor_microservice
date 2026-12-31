package media

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go_mediaprocessor_microservice/internal/processor"
	"golang.org/x/image/webp"
)

const (
	maxImagePixels = 40_000_000
	maxImageSide   = 16_383
	maxWebPBytes   = 32 * processor.MiB
	maxBMPPNGBytes = 192 * processor.MiB
)

func imageHeader(source string, stage string) (image.Config, string, error) {
	input, err := os.Open(source)
	if err != nil {
		return image.Config{}, "", processor.Fail(processor.InvalidMedia, stage, "Cannot open the input image.")
	}
	defer input.Close()
	header := bufio.NewReader(input)
	magic, _ := header.Peek(2)
	var config image.Config
	var format string
	if string(magic) == "BM" {
		config, err = bmpHeader(header)
		format = "bmp"
	} else {
		config, format, err = image.DecodeConfig(header)
	}
	if errors.Is(err, image.ErrFormat) {
		return config, "", processor.Fail(processor.Unsupported, stage, "Unrecognized image format.")
	}
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return config, "", processor.Fail(processor.InvalidMedia, stage, "Invalid image header.")
	}
	if !boundedImage(config.Width, config.Height) {
		return config, "", processor.Fail(processor.BudgetExceeded, stage, "Image dimensions exceed the decoded pixel budget.")
	}
	return config, format, nil
}

// Read dimensions only; FFmpeg validates and decodes the pixel data and compression.
func bmpHeader(r io.Reader) (image.Config, error) {
	var header [26]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return image.Config{}, err
	}
	dibSize := binary.LittleEndian.Uint32(header[14:18])
	if dibSize == 12 {
		return image.Config{
			Width: int(binary.LittleEndian.Uint16(header[18:20])), Height: int(binary.LittleEndian.Uint16(header[20:22])),
		}, nil
	}
	if dibSize < 40 {
		return image.Config{}, errors.New("invalid BMP DIB header")
	}
	width := int64(int32(binary.LittleEndian.Uint32(header[18:22])))
	height := int64(int32(binary.LittleEndian.Uint32(header[22:26])))
	if height < 0 {
		height = -height
	}
	return image.Config{Width: int(width), Height: int(height)}, nil
}

func boundedImage(width, height int) bool {
	return width > 0 && height > 0 && width <= maxImageSide && height <= maxImageSide && width <= maxImagePixels/height
}

func (Tools) Images(ctx context.Context, source, directory string, productImage bool) (map[string]processor.Asset, error) {
	const stage = "image"
	config, format, err := imageHeader(source, stage)
	if err != nil {
		return nil, err
	}
	extension := strings.TrimPrefix(filepath.Ext(source), ".")
	if extension == "jpg" {
		extension = "jpeg"
	}
	if format != extension || productImage && format == "webp" {
		return nil, processor.Fail(processor.Unsupported, stage, "Image content does not match an allowed extension.")
	}
	// Debian does not guarantee a BMP loader. Convert only after checking the BMP header.
	if format == "bmp" {
		png := filepath.Join(directory, "bmp-intermediate.png")
		if err := ffmpeg(ctx, source, stage, processor.InvalidMedia, maxBMPPNGBytes, []string{"-f", "image2", "-c:v", "bmp"},
			[]string{"-frames:v", "1", "-threads", "2", "-c:v", "png", png}); err != nil {
			return nil, err
		}
		source = png
	}

	// Use a single frame and reject truncated files rather than publishing partial images.
	input := source + "[fail-on=warning]"
	headers, err := run(ctx, directory, stage, processor.InvalidMedia, 0, "/usr/bin/vipsheader", "-a", input)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(headers), "\n") {
		value, ok := strings.CutPrefix(line, "orientation: ")
		if ok && (value == "5" || value == "6" || value == "7" || value == "8") {
			config.Width, config.Height = config.Height, config.Width
			break
		}
	}
	if productImage && config.Width < 500 {
		return nil, processor.Fail(processor.InvalidMedia, stage, "Product image must be at least 500 pixels wide after orientation.")
	}

	images := make(map[string]processor.Asset)
	for _, size := range processor.Sizes() {
		width := config.Width
		options := "[strip]"
		if size.Width == 0 {
			options = "[Q=85,strip]"
		} else {
			width = min(size.Width, width)
		}
		height := max(1, int(math.Round(float64(config.Height)*float64(width)/float64(config.Width))))
		output := filepath.Join(directory, size.Label+".webp")
		_, err := run(ctx, directory, stage, processor.InvalidMedia, maxWebPBytes, "/usr/bin/vipsthumbnail",
			"--size", strconv.Itoa(width)+"x", "--output", output+options, input)
		if err != nil {
			return nil, err
		}
		n, err := outputSize(output, maxWebPBytes, stage, processor.EncodeFailed)
		if err != nil {
			return nil, err
		}
		actualWidth, actualHeight, err := verifyWebP(output)
		if err != nil || actualWidth != width || actualHeight != height {
			return nil, processor.Fail(processor.EncodeFailed, stage, "Encoded WebP does not have the expected dimensions or failed to decode.")
		}
		images[size.Label] = processor.Asset{ScreenSize: size.Label, Width: actualWidth, Height: actualHeight, MIMEType: "image/webp", Bytes: n}
	}
	return images, nil
}

func verifyWebP(file string) (int, int, error) {
	input, err := os.Open(file)
	if err != nil {
		return 0, 0, err
	}
	defer input.Close()
	config, err := webp.DecodeConfig(input)
	if err != nil {
		return 0, 0, err
	}
	if !boundedImage(config.Width, config.Height) {
		return 0, 0, errors.New("WebP exceeds decoded image limits")
	}
	if _, err := input.Seek(0, 0); err != nil {
		return 0, 0, err
	}
	output, err := webp.Decode(input)
	if err != nil {
		return 0, 0, err
	}
	return output.Bounds().Dx(), output.Bounds().Dy(), nil
}
