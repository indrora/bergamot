package upload

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

// StripMetadata rewrites a JPEG or PNG in place without its metadata
// segments. Other types are left untouched.
func StripMetadata(path, mimeType string) error {
	switch mimeType {
	case "image/jpeg":
		return rewrite(path, stripJPEG)
	case "image/png":
		return rewrite(path, stripPNG)
	}
	return nil
}

func rewrite(path string, fn func(in []byte) ([]byte, error)) error {
	in, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out, err := fn(in)
	if err != nil {
		return err
	}
	if bytes.Equal(in, out) {
		return nil
	}
	return os.WriteFile(path, out, 0o644)
}

// stripJPEG drops APP1..APP13, APP15 and COM segments. APP0 (JFIF) and
// APP14 (Adobe colour transform) are kept because decoders rely on them.
func stripJPEG(in []byte) ([]byte, error) {
	if len(in) < 4 || in[0] != 0xFF || in[1] != 0xD8 {
		return nil, errors.New("not a JPEG")
	}
	out := make([]byte, 0, len(in))
	out = append(out, 0xFF, 0xD8)
	i := 2
	for i+4 <= len(in) {
		if in[i] != 0xFF {
			return nil, errors.New("bad JPEG marker")
		}
		marker := in[i+1]
		// Padding bytes between markers are allowed.
		if marker == 0xFF {
			i++
			continue
		}
		// SOS: copy the rest verbatim (entropy-coded data, then EOI).
		if marker == 0xDA {
			out = append(out, in[i:]...)
			return out, nil
		}
		// Standalone markers without a length.
		if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			out = append(out, 0xFF, marker)
			i += 2
			continue
		}
		if marker == 0xD9 { // EOI before SOS; odd but valid
			out = append(out, 0xFF, 0xD9)
			return out, nil
		}
		segLen := int(binary.BigEndian.Uint16(in[i+2 : i+4]))
		if segLen < 2 || i+2+segLen > len(in) {
			return nil, errors.New("truncated JPEG segment")
		}
		drop := (marker >= 0xE1 && marker <= 0xED) || marker == 0xEF || marker == 0xFE
		if !drop {
			out = append(out, in[i:i+2+segLen]...)
		}
		i += 2 + segLen
	}
	return nil, errors.New("JPEG has no scan data")
}

var pngSig = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}

// stripPNG drops textual and timestamp chunks.
func stripPNG(in []byte) ([]byte, error) {
	if !bytes.HasPrefix(in, pngSig) {
		return nil, errors.New("not a PNG")
	}
	dropped := map[string]bool{"tEXt": true, "zTXt": true, "iTXt": true, "eXIf": true, "tIME": true}
	out := make([]byte, 0, len(in))
	out = append(out, pngSig...)
	r := bytes.NewReader(in[len(pngSig):])
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			return nil, errors.New("truncated PNG chunk header")
		}
		length := binary.BigEndian.Uint32(hdr[:4])
		ctype := string(hdr[4:8])
		if length > uint32(r.Len()) {
			return nil, errors.New("truncated PNG chunk")
		}
		chunk := make([]byte, 8+int(length)+4)
		copy(chunk, hdr[:])
		if _, err := io.ReadFull(r, chunk[8:]); err != nil {
			return nil, errors.New("truncated PNG chunk")
		}
		if !dropped[ctype] {
			out = append(out, chunk...)
		}
		if ctype == "IEND" {
			return out, nil
		}
	}
}
