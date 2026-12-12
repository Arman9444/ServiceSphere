package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
)

// Image metadata removal.
//
// Phone photos carry EXIF/XMP metadata: GPS position, device serial numbers,
// capture time. Service images are public, so that metadata is removed before
// a file is stored. The image data itself is copied byte for byte (no
// re-encoding, so no quality loss). Only the JPEG orientation flag is kept,
// so portrait photos still display the right way up.

var errBadImage = errors.New("malformed image")

// StripMetadata returns data without metadata for JPEG, PNG and WebP; other
// content types are returned unchanged.
func StripMetadata(contentType string, data []byte) ([]byte, error) {
	switch contentType {
	case "image/jpeg":
		return stripJPEG(data)
	case "image/png":
		return stripPNG(data)
	case "image/webp":
		return stripWebP(data)
	}
	return data, nil
}

// stripJPEG drops APP1 (EXIF, XMP), APP2 "MPF", APP13 (IPTC) and COM
// segments, and anything after the end-of-image marker (phones append a
// second "multi-picture" JPEG there, with its own EXIF and GPS). APP0 (JFIF),
// APP2 ICC colour profiles and APP14 (Adobe colour transform) are kept because
// they change how the pixels are decoded.
func stripJPEG(data []byte) ([]byte, error) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, errBadImage
	}
	out := bytes.NewBuffer(make([]byte, 0, len(data)))
	out.Write(data[:2]) // SOI
	orientation := uint16(0)
	wroteOrientation := false
	seenScan := false
	i := 2
	for {
		// Markers may be preceded by any number of 0xFF fill bytes.
		if i >= len(data) || data[i] != 0xFF {
			return nil, errBadImage
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			return nil, errBadImage
		}
		marker := data[i]
		i++
		if marker == 0xD9 { // EOI: drop any trailer
			if !seenScan {
				return nil, errBadImage
			}
			out.Write([]byte{0xFF, 0xD9})
			return out.Bytes(), nil
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) { // standalone markers
			out.Write([]byte{0xFF, marker})
			continue
		}
		if i+2 > len(data) {
			return nil, errBadImage
		}
		n := int(binary.BigEndian.Uint16(data[i : i+2]))
		if n < 2 || i+n > len(data) {
			return nil, errBadImage
		}
		seg := data[i : i+n] // length bytes + payload
		i += n
		switch {
		case marker == 0xE1: // APP1: EXIF or XMP
			if o := exifOrientation(seg[2:]); o > 1 && !seenScan {
				orientation = o
			}
			continue
		case marker == 0xE2 && bytes.HasPrefix(seg[2:], []byte("MPF\x00")):
			continue
		case marker == 0xED, marker == 0xFE: // APP13 (IPTC), COM
			continue
		}
		// Write the orientation after JFIF/APP0 (or first, if there is none).
		if orientation > 1 && !wroteOrientation && marker != 0xE0 {
			out.Write(orientationSegment(orientation))
			wroteOrientation = true
		}
		out.Write([]byte{0xFF, marker})
		out.Write(seg)
		if marker != 0xDA {
			continue
		}
		// SOS: entropy-coded data runs to the next marker. Inside it, 0xFF is
		// followed by 0x00 (stuffing) or a restart marker.
		seenScan = true
		j := i
		for {
			if j+1 >= len(data) {
				return nil, errBadImage
			}
			if data[j] == 0xFF {
				nb := data[j+1]
				if nb == 0x00 || (nb >= 0xD0 && nb <= 0xD7) {
					j += 2
					continue
				}
				if nb != 0xFF {
					break
				}
			}
			j++
		}
		out.Write(data[i:j])
		i = j
	}
}

// exifOrientation reads tag 0x0112 from an APP1 EXIF payload, or returns 0.
func exifOrientation(p []byte) uint16 {
	if len(p) < 14 || !bytes.Equal(p[:6], []byte("Exif\x00\x00")) {
		return 0
	}
	t := p[6:]
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	off := int(bo.Uint32(t[4:8]))
	if off < 8 || off+2 > len(t) {
		return 0
	}
	count := int(bo.Uint16(t[off : off+2]))
	for k := 0; k < count; k++ {
		e := off + 2 + 12*k
		if e+12 > len(t) {
			return 0
		}
		if bo.Uint16(t[e:e+2]) == 0x0112 && bo.Uint16(t[e+2:e+4]) == 3 { // SHORT
			if v := bo.Uint16(t[e+8 : e+10]); v >= 1 && v <= 8 {
				return v
			}
			return 0
		}
	}
	return 0
}

// orientationSegment builds a minimal APP1 EXIF segment holding only the
// orientation tag (big-endian TIFF, one IFD entry).
func orientationSegment(o uint16) []byte {
	tiff := []byte{
		'M', 'M', 0x00, 0x2A, 0x00, 0x00, 0x00, 0x08, // header, IFD0 at offset 8
		0x00, 0x01, // one entry
		0x01, 0x12, 0x00, 0x03, 0x00, 0x00, 0x00, 0x01, byte(o >> 8), byte(o), 0x00, 0x00, // Orientation, SHORT, count 1
		0x00, 0x00, 0x00, 0x00, // no next IFD
	}
	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	return append(seg, payload...)
}

// stripPNG drops ancillary text, time and EXIF chunks. Every remaining chunk
// is copied unchanged (its CRC still matches). CRCs are checked so a corrupt
// file is rejected rather than stored.
func stripPNG(data []byte) ([]byte, error) {
	sig := []byte("\x89PNG\r\n\x1a\n")
	if !bytes.HasPrefix(data, sig) {
		return nil, errBadImage
	}
	drop := map[string]bool{"eXIf": true, "tEXt": true, "zTXt": true, "iTXt": true, "tIME": true}
	out := bytes.NewBuffer(make([]byte, 0, len(data)))
	out.Write(sig)
	i := len(sig)
	for i < len(data) {
		if i+12 > len(data) {
			return nil, errBadImage
		}
		n := int(binary.BigEndian.Uint32(data[i : i+4]))
		if n < 0 || i+12+n > len(data) {
			return nil, errBadImage
		}
		typ := string(data[i+4 : i+8])
		chunk := data[i : i+12+n]
		if crc32.ChecksumIEEE(chunk[4:8+n]) != binary.BigEndian.Uint32(chunk[8+n:]) {
			return nil, errBadImage
		}
		if !drop[typ] {
			out.Write(chunk)
		}
		i += 12 + n
		if typ == "IEND" {
			return out.Bytes(), nil
		}
	}
	return nil, errBadImage
}

// stripWebP drops the EXIF and XMP chunks of an extended WebP file and clears
// their flags in the VP8X header. Simple (lossy/lossless-only) WebP files have
// no metadata chunks.
func stripWebP(data []byte) ([]byte, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, errBadImage
	}
	size := int(binary.LittleEndian.Uint32(data[4:8]))
	if size+8 > len(data) || size < 4 {
		return nil, errBadImage
	}
	body := bytes.NewBuffer(make([]byte, 0, len(data)))
	i := 12
	for i < size+8 {
		if i+8 > len(data) {
			return nil, errBadImage
		}
		typ := string(data[i : i+4])
		n := int(binary.LittleEndian.Uint32(data[i+4 : i+8]))
		padded := n + n%2
		if n < 0 || i+8+padded > len(data) {
			return nil, errBadImage
		}
		chunk := data[i : i+8+padded]
		switch typ {
		case "EXIF", "XMP ":
		case "VP8X":
			c := append([]byte(nil), chunk...)
			if n > 0 {
				c[8] &^= 0x08 | 0x04 // EXIF and XMP flags
			}
			body.Write(c)
		default:
			body.Write(chunk)
		}
		i += 8 + padded
	}
	out := make([]byte, 12, 12+body.Len())
	copy(out, data[:12])
	binary.LittleEndian.PutUint32(out[4:8], uint32(4+body.Len()))
	return append(out, body.Bytes()...), nil
}
