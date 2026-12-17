package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"sort"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	"github.com/kokizzu/hakuneko-modern/model"
)

const (
	maxAdSignatureImageBytes  = 80 << 20
	maxAdSignatureImagePixels = 50_000_000
	perceptualSampleSize      = 32
	perceptualFrequencySize   = 8
)

var perceptualDCTBasis = makePerceptualDCTBasis()

// ComputeImageSignature returns an exact content hash and a compact perceptual
// hash for an image. The perceptual hash is used to find review candidates; it
// does not classify an image as an advertisement by itself.
func ComputeImageSignature(data []byte) (model.AdImageSignature, error) {
	if len(data) == 0 {
		return model.AdImageSignature{}, errors.New("image data is empty")
	}
	if len(data) > maxAdSignatureImageBytes {
		return model.AdImageSignature{}, fmt.Errorf("image data exceeds %d MiB", maxAdSignatureImageBytes>>20)
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return model.AdImageSignature{}, fmt.Errorf("decode image dimensions: %w", err)
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > maxAdSignatureImagePixels {
		return model.AdImageSignature{}, fmt.Errorf("image dimensions %dx%d exceed the signature limit", config.Width, config.Height)
	}
	decoded, decodedFormat, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return model.AdImageSignature{}, fmt.Errorf("decode image pixels: %w", err)
	}
	if decodedFormat != format {
		return model.AdImageSignature{}, fmt.Errorf("image format changed between header and pixel decode: %q to %q", format, decodedFormat)
	}

	sum := sha256.Sum256(data)
	return model.AdImageSignature{
		SHA256:         hex.EncodeToString(sum[:]),
		ByteSize:       int64(len(data)),
		PerceptualAlgo: "phash64-v1",
		PerceptualHash: perceptualHash(decoded),
		Width:          config.Width,
		Height:         config.Height,
		Format:         format,
	}, nil
}

func perceptualHash(source image.Image) string {
	gray := [perceptualSampleSize][perceptualSampleSize]float64{}
	var average float64
	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	for y := 0; y < perceptualSampleSize; y++ {
		sourceY := bounds.Min.Y + min(height-1, (2*y+1)*height/(2*perceptualSampleSize))
		for x := 0; x < perceptualSampleSize; x++ {
			sourceX := bounds.Min.X + min(width-1, (2*x+1)*width/(2*perceptualSampleSize))
			red, green, blue, alpha := source.At(sourceX, sourceY).RGBA()
			if alpha < 0xffff {
				red += 0xffff - alpha
				green += 0xffff - alpha
				blue += 0xffff - alpha
				red = min(red, uint32(0xffff))
				green = min(green, uint32(0xffff))
				blue = min(blue, uint32(0xffff))
			}
			luminance := (0.299*float64(red) + 0.587*float64(green) + 0.114*float64(blue)) / 65535
			gray[y][x] = luminance
			average += luminance
		}
	}
	average /= perceptualSampleSize * perceptualSampleSize

	var coefficients [perceptualFrequencySize][perceptualFrequencySize]float64
	orderedCoefficients := make([]float64, 0, perceptualFrequencySize*perceptualFrequencySize-1)
	for vertical := 0; vertical < perceptualFrequencySize; vertical++ {
		for horizontal := 0; horizontal < perceptualFrequencySize; horizontal++ {
			if vertical == 0 && horizontal == 0 {
				continue
			}
			var coefficient float64
			for y := 0; y < perceptualSampleSize; y++ {
				for x := 0; x < perceptualSampleSize; x++ {
					coefficient += gray[y][x] * perceptualDCTBasis[x][horizontal] * perceptualDCTBasis[y][vertical]
				}
			}
			coefficients[vertical][horizontal] = coefficient
			orderedCoefficients = append(orderedCoefficients, coefficient)
		}
	}
	sort.Float64s(orderedCoefficients)
	median := orderedCoefficients[len(orderedCoefficients)/2]

	var hash uint64
	if average >= 0.5 {
		hash |= 1 << 63
	}
	bit := uint(0)
	for vertical := 0; vertical < perceptualFrequencySize; vertical++ {
		for horizontal := 0; horizontal < perceptualFrequencySize; horizontal++ {
			if vertical == 0 && horizontal == 0 {
				continue
			}
			if coefficients[vertical][horizontal] > median {
				hash |= 1 << bit
			}
			bit++
		}
	}
	return fmt.Sprintf("%016x", hash)
}

func makePerceptualDCTBasis() [perceptualSampleSize][perceptualFrequencySize]float64 {
	var basis [perceptualSampleSize][perceptualFrequencySize]float64
	for coordinate := 0; coordinate < perceptualSampleSize; coordinate++ {
		for frequency := 0; frequency < perceptualFrequencySize; frequency++ {
			basis[coordinate][frequency] = math.Cos(float64(2*coordinate+1) * float64(frequency) * math.Pi / (2 * perceptualSampleSize))
		}
	}
	return basis
}
