package storage

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func testImage() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for x := 0; x < 32; x++ {
		for y := 0; y < 16; y++ {
			img.Set(x, y, color.RGBA{uint8(x * 8), uint8(y * 16), 90, 255})
		}
	}
	return img
}

// exifSegment builds an APP1 EXIF segment (little-endian TIFF) with an
// orientation tag and a fake GPS marker string.
func exifSegment(orientation uint16) []byte {
	var t bytes.Buffer
	t.WriteString("II*\x00")
	_ = binary.Write(&t, binary.LittleEndian, uint32(8))
	_ = binary.Write(&t, binary.LittleEndian, uint16(1))
	_ = binary.Write(&t, binary.LittleEndian, []uint16{0x0112, 3})
	_ = binary.Write(&t, binary.LittleEndian, uint32(1))
	_ = binary.Write(&t, binary.LittleEndian, []uint16{orientation, 0})
	_ = binary.Write(&t, binary.LittleEndian, uint32(0))
	t.WriteString("GPS 23.8103N 90.4125E serial SN-12345")
	payload := append([]byte("Exif\x00\x00"), t.Bytes()...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	return append(seg, payload...)
}

func TestStripJPEG(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, testImage(), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	clean := buf.Bytes()
	// Insert EXIF, an XMP packet and a comment after SOI, and append an
	// MPF-style second image with its own GPS data after EOI.
	xmp := jpegSegment(0xE1, "http://ns.adobe.com/xap/1.0/\x00GPS1")
	com := jpegSegment(0xFE, "secret!!")
	var dirty []byte
	dirty = append(dirty, clean[:2]...)
	dirty = append(dirty, exifSegment(6)...)
	dirty = append(dirty, xmp...)
	dirty = append(dirty, com...)
	dirty = append(dirty, clean[2:]...)
	dirty = append(dirty, []byte("\xFF\xD8\xFF\xE1 trailer GPS 23.81N")...)

	out, err := StripMetadata("image/jpeg", dirty)
	if err != nil {
		t.Fatalf("strip: %v", err)
	}
	for _, leak := range []string{"GPS", "SN-12345", "secret", "trailer", "adobe"} {
		if bytes.Contains(out, []byte(leak)) {
			t.Errorf("stripped JPEG still contains %q", leak)
		}
	}
	if got := exifOrientation(findAPP1(t, out)); got != 6 {
		t.Errorf("orientation = %d, want 6 (kept so photos display upright)", got)
	}
	if !bytes.HasSuffix(out, []byte{0xFF, 0xD9}) {
		t.Error("stripped JPEG must end at EOI")
	}
	a, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("stripped JPEG does not decode: %v", err)
	}
	b, _ := jpeg.Decode(bytes.NewReader(clean))
	if a.Bounds() != b.Bounds() {
		t.Fatalf("bounds changed: %v vs %v", a.Bounds(), b.Bounds())
	}
	for x := 0; x < 32; x += 7 {
		if a.At(x, 5) != b.At(x, 5) {
			t.Fatalf("pixels changed at x=%d", x)
		}
	}

	// A file with no metadata passes through unchanged.
	same, err := StripMetadata("image/jpeg", clean)
	if err != nil || !bytes.Equal(same, clean) {
		t.Errorf("clean JPEG changed (err %v)", err)
	}
	// Truncated or fake JPEGs are rejected.
	for _, bad := range [][]byte{clean[:len(clean)/2], []byte("\xFF\xD8not a jpeg")} {
		if _, err := StripMetadata("image/jpeg", bad); err == nil {
			t.Error("malformed JPEG accepted")
		}
	}
}

func jpegSegment(marker byte, payload string) []byte {
	seg := []byte{0xFF, marker, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	return append(seg, payload...)
}

func findAPP1(t *testing.T, b []byte) []byte {
	t.Helper()
	i := bytes.Index(b, []byte{0xFF, 0xE1})
	if i < 0 {
		t.Fatal("no APP1 segment")
	}
	n := int(binary.BigEndian.Uint16(b[i+2:]))
	return b[i+4 : i+2+n]
}

func pngChunk(typ string, data []byte) []byte {
	c := make([]byte, 8, 12+len(data))
	binary.BigEndian.PutUint32(c, uint32(len(data)))
	copy(c[4:], typ)
	c = append(c, data...)
	return binary.BigEndian.AppendUint32(c, crc32.ChecksumIEEE(c[4:]))
}

func TestStripPNG(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, testImage()); err != nil {
		t.Fatal(err)
	}
	clean := buf.Bytes()
	ihdrEnd := 8 + 12 + 13
	var dirty []byte
	dirty = append(dirty, clean[:ihdrEnd]...)
	dirty = append(dirty, pngChunk("tEXt", []byte("Comment\x00home address"))...)
	dirty = append(dirty, pngChunk("eXIf", []byte("MM\x00*GPS"))...)
	dirty = append(dirty, clean[ihdrEnd:]...)

	out, err := StripMetadata("image/png", dirty)
	if err != nil {
		t.Fatalf("strip: %v", err)
	}
	if bytes.Contains(out, []byte("home address")) || bytes.Contains(out, []byte("GPS")) {
		t.Error("stripped PNG still has metadata")
	}
	if !bytes.Equal(out, clean) {
		t.Error("stripped PNG should equal the original without the metadata chunks")
	}
	if _, err := png.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("stripped PNG does not decode: %v", err)
	}
	corrupt := append([]byte(nil), clean...)
	corrupt[ihdrEnd-2] ^= 0xFF // breaks the IHDR CRC
	if _, err := StripMetadata("image/png", corrupt); err == nil {
		t.Error("PNG with a bad CRC accepted")
	}
}

func riffChunk(typ string, data []byte) []byte {
	c := make([]byte, 8, 9+len(data))
	copy(c, typ)
	binary.LittleEndian.PutUint32(c[4:], uint32(len(data)))
	c = append(c, data...)
	if len(data)%2 == 1 {
		c = append(c, 0)
	}
	return c
}

func TestStripWebP(t *testing.T) {
	vp8x := make([]byte, 10)
	vp8x[0] = 0x08 | 0x04 // EXIF + XMP present
	var body []byte
	body = append(body, riffChunk("VP8X", vp8x)...)
	body = append(body, riffChunk("VP8L", []byte{0x2f, 1, 2, 3, 4})...) // odd length: padded
	body = append(body, riffChunk("EXIF", []byte("GPS 23.81N"))...)
	body = append(body, riffChunk("XMP ", []byte("<x:xmpmeta>GPS</x:xmpmeta>"))...)
	file := append([]byte("RIFF\x00\x00\x00\x00WEBP"), body...)
	binary.LittleEndian.PutUint32(file[4:], uint32(4+len(body)))

	out, err := StripMetadata("image/webp", file)
	if err != nil {
		t.Fatalf("strip: %v", err)
	}
	if strings.Contains(string(out), "GPS") {
		t.Error("stripped WebP still has metadata")
	}
	if got := int(binary.LittleEndian.Uint32(out[4:])); got != len(out)-8 {
		t.Errorf("RIFF size = %d, want %d", got, len(out)-8)
	}
	if out[20]&(0x08|0x04) != 0 {
		t.Error("VP8X metadata flags not cleared")
	}
	if DetectType(out) != "image/webp" {
		t.Error("output is no longer detected as WebP")
	}
}

func TestSaveStripsMetadata(t *testing.T) {
	l, err := NewLocal(t.TempDir(), "http://x/uploads")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, testImage(), nil)
	dirty := append(append(append([]byte(nil), buf.Bytes()[:2]...), exifSegment(1)...), buf.Bytes()[2:]...)
	s, err := l.Save(Public, bytes.NewReader(dirty), 1<<20, "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	f, err := l.Open(Public, s.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var stored bytes.Buffer
	_, _ = stored.ReadFrom(f)
	if bytes.Contains(stored.Bytes(), []byte("GPS")) || int64(stored.Len()) != s.Size {
		t.Errorf("stored file still has metadata or wrong size (%d vs %d)", stored.Len(), s.Size)
	}
	if _, err := l.Save(Public, strings.NewReader("\xFF\xD8\xFF\xE0broken"), 1<<20, "image/jpeg"); err == nil {
		t.Error("broken JPEG was stored")
	}
}
