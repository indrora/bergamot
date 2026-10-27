package upload

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"testing"
)

func pngChunk(typ string, data []byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(len(data)))
	b.WriteString(typ)
	b.Write(data)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	return b.Bytes()
}

func TestStripPNG(t *testing.T) {
	in := append([]byte{}, pngSig...)
	in = append(in, pngChunk("IHDR", make([]byte, 13))...)
	in = append(in, pngChunk("tEXt", []byte("Comment\x00secret"))...)
	in = append(in, pngChunk("IDAT", []byte{1, 2, 3})...)
	in = append(in, pngChunk("eXIf", []byte("exif"))...)
	in = append(in, pngChunk("IEND", nil)...)
	out, err := stripPNG(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"tEXt", "secret", "eXIf"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("%s survived", bad)
		}
	}
	for _, good := range []string{"IHDR", "IDAT", "IEND"} {
		if !bytes.Contains(out, []byte(good)) {
			t.Errorf("%s lost", good)
		}
	}
	if _, err := stripPNG([]byte("not png")); err == nil {
		t.Error("expected error for non-PNG")
	}
}

func jpegSeg(marker byte, payload []byte) []byte {
	b := []byte{0xFF, marker}
	b = binary.BigEndian.AppendUint16(b, uint16(len(payload)+2))
	return append(b, payload...)
}

func TestStripJPEG(t *testing.T) {
	in := []byte{0xFF, 0xD8}
	in = append(in, jpegSeg(0xE0, []byte("JFIF\x00"))...)
	in = append(in, jpegSeg(0xE1, []byte("Exif\x00\x00secret"))...)
	in = append(in, jpegSeg(0xFE, []byte("a comment"))...)
	in = append(in, jpegSeg(0xDB, []byte{0, 1, 2})...) // DQT
	in = append(in, jpegSeg(0xDA, []byte{1})...)       // SOS
	in = append(in, []byte{0xAB, 0xCD, 0xFF, 0xD9}...)
	out, err := stripJPEG(in)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("Exif")) || bytes.Contains(out, []byte("comment")) {
		t.Errorf("metadata survived: %x", out)
	}
	if !bytes.Contains(out, []byte("JFIF")) {
		t.Error("APP0 lost")
	}
	if !bytes.HasSuffix(out, []byte{0xAB, 0xCD, 0xFF, 0xD9}) {
		t.Error("scan data not copied verbatim")
	}
	if _, err := stripJPEG([]byte{0xFF, 0xD8, 0xFF}); err == nil {
		t.Error("expected error for truncated JPEG")
	}
}

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		`..\..\evil"name.png`: `evil_name.png`,
		"":                    "file",
		"ok.txt":              "ok.txt",
		"a\x00b":              "a_b",
	}
	for in, want := range cases {
		if got := SanitizeName(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestExtFor(t *testing.T) {
	if e := extFor("image/jpeg", "x.JPEG"); e != ".jpg" {
		t.Error(e)
	}
	if e := extFor("application/octet-stream", "thing.tar.gz"); e != ".gz" {
		t.Error(e)
	}
	if e := extFor("application/octet-stream", "x.ex e"); e != "" {
		t.Error(e)
	}
}
