package domain

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math/bits"
	"strconv"
	"testing"
)

func TestComputeImageSignatureIsStableAcrossResizeAndEncoding(t *testing.T) {
	original := advertisementFixture(320, 180)
	resized := advertisementFixture(160, 90)

	originalSignature, err := ComputeImageSignature(encodePNG(t, original))
	if err != nil {
		t.Fatalf("ComputeImageSignature(original) error = %v", err)
	}
	resizedBytes := encodeJPEG(t, resized)
	resizedSignature, err := ComputeImageSignature(resizedBytes)
	if err != nil {
		t.Fatalf("ComputeImageSignature(resized) error = %v", err)
	}
	if originalSignature.SHA256 == resizedSignature.SHA256 {
		t.Fatal("different encodings unexpectedly had the same exact hash")
	}
	if got := imageHashDistance(originalSignature.PerceptualHash, resizedSignature.PerceptualHash); got > 8 {
		t.Fatalf("perceptual hashes differ by %d bits; want at most 8", got)
	}
	if originalSignature.Width != 320 || originalSignature.Height != 180 || originalSignature.Format != "png" {
		t.Fatalf("original signature = %+v; want PNG dimensions 320x180", originalSignature)
	}
	if resizedSignature.Width != 160 || resizedSignature.Height != 90 || resizedSignature.Format != "jpeg" {
		t.Fatalf("resized signature = %+v; want JPEG dimensions 160x90", resizedSignature)
	}
	if len(originalSignature.SHA256) != 64 || len(originalSignature.PerceptualHash) != 16 {
		t.Fatalf("signature hashes have invalid length: %+v", originalSignature)
	}
}

func TestComputeImageSignatureRejectsNonImages(t *testing.T) {
	if _, err := ComputeImageSignature([]byte("<html>ad unavailable</html>")); err == nil {
		t.Fatal("ComputeImageSignature accepted HTML")
	}
	if _, err := ComputeImageSignature(nil); err == nil {
		t.Fatal("ComputeImageSignature accepted an empty body")
	}
}

func advertisementFixture(width, height int) *image.RGBA {
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.RGBA{R: 235, G: 225, B: 220, A: 255}}, image.Point{}, draw.Src)
	fill := func(x0, y0, x1, y1 int, shade uint8) {
		r0 := image.Rect(x0*width/320, y0*height/180, x1*width/320, y1*height/180)
		draw.Draw(canvas, r0, &image.Uniform{C: color.RGBA{R: shade, G: shade, B: shade, A: 255}}, image.Point{}, draw.Src)
	}
	fill(0, 0, 320, 42, 190)
	fill(24, 56, 270, 80, 58)
	fill(24, 91, 250, 101, 78)
	fill(24, 113, 268, 122, 92)
	fill(24, 134, 61, 171, 24)
	for y := 0; y < 7; y++ {
		for x := 0; x < 7; x++ {
			if (x+y)%2 == 0 {
				fill(28+x*4, 138+y*4, 31+x*4, 141+y*4, 250)
			}
		}
	}
	fill(210, 105, 298, 180, 40)
	return canvas
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var output bytes.Buffer
	if err := png.Encode(&output, img); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var output bytes.Buffer
	if err := jpeg.Encode(&output, img, &jpeg.Options{Quality: 82}); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func imageHashDistance(left, right string) int {
	if len(left) != len(right) || len(left) != 16 {
		return 64
	}
	leftValue, err := strconv.ParseUint(left, 16, 64)
	if err != nil {
		return 64
	}
	rightValue, err := strconv.ParseUint(right, 16, 64)
	if err != nil {
		return 64
	}
	return bits.OnesCount64(leftValue ^ rightValue)
}
