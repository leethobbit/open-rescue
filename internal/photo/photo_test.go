package photo

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func solid(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 80, 255})
		}
	}
	return img
}

func TestResizesLargePNG(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, solid(3000, 2000)); err != nil {
		t.Fatal(err)
	}
	r, err := Process(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if r.Width != 1600 || r.Height != 1066 {
		t.Errorf("display = %dx%d, want 1600x1066", r.Width, r.Height)
	}
	thumb, err := jpeg.DecodeConfig(bytes.NewReader(r.Thumb))
	if err != nil || thumb.Width != 480 {
		t.Errorf("thumb = %+v, %v", thumb, err)
	}
}

// withOrientation splices a minimal big-endian EXIF APP1 segment after SOI.
func withOrientation(jpg []byte, o byte) []byte {
	payload := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08" + // TIFF header, IFD0 at 8
		"\x00\x01" + // one entry
		"\x01\x12\x00\x03\x00\x00\x00\x01\x00") // Orientation, SHORT, count 1, value...
	payload = append(payload, o, 0, 0, 0, 0, 0, 0) // value pad + next IFD = 0
	seg := []byte{0xFF, 0xE1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	out := append([]byte{}, jpg[:2]...)
	out = append(out, seg...)
	out = append(out, payload...)
	return append(out, jpg[2:]...)
}

func TestAppliesExifRotation(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, solid(40, 20), nil); err != nil {
		t.Fatal(err)
	}
	data := withOrientation(buf.Bytes(), 6)
	if got := exifOrientation(data); got != 6 {
		t.Fatalf("exifOrientation = %d, want 6", got)
	}
	r, err := Process(data)
	if err != nil {
		t.Fatal(err)
	}
	if r.Width != 20 || r.Height != 40 {
		t.Errorf("rotated display = %dx%d, want 20x40", r.Width, r.Height)
	}
	if got := exifOrientation(r.Display); got != 1 {
		t.Error("re-encoded output should carry no EXIF")
	}
}

func TestRejectsNonImages(t *testing.T) {
	if _, err := Process([]byte("not an image at all")); !errors.Is(err, ErrUnsupported) {
		t.Errorf("got %v, want ErrUnsupported", err)
	}
}
