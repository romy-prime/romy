package intake

import (
	"archive/zip"
	"bytes"
	"context"
	"image/png"
	"strings"
	"testing"
)

func TestSTLParserAnd3DPreviewRenderer(t *testing.T) {
	// Simple unit cube ASCII STL (2 triangles on one face + pyramid for volume).
	asciiSTL := `solid test_bracket
facet normal 0 0 1
  outer loop
    vertex 0 0 0
    vertex 20 0 0
    vertex 20 10 0
  endloop
endfacet
facet normal 0 0 1
  outer loop
    vertex 0 0 0
    vertex 20 10 0
    vertex 0 10 0
  endloop
endfacet
facet normal 0 1 0
  outer loop
    vertex 0 0 0
    vertex 20 0 0
    vertex 10 5 15
  endloop
endfacet
facet normal 1 0 0
  outer loop
    vertex 20 0 0
    vertex 20 10 0
    vertex 10 5 15
  endloop
endfacet
endsolid test_bracket
`
	res, err := Process(context.Background(), "mounting_bracket.stl", []byte(asciiSTL), PolicyAuto, true)
	if err != nil {
		t.Fatalf("Process STL failed: %v", err)
	}
	if res.Category != "mesh3d" || res.StorageMode != PolicyVivid || !res.KeepOriginal {
		t.Fatalf("expected vivid mesh3d storage, got: %+v", res)
	}
	if res.STL == nil || res.STL.TriangleCount != 4 || res.STL.SizeX != 20 || res.STL.SizeY != 10 || res.STL.SizeZ != 15 {
		t.Fatalf("unexpected STL geometry: %+v", res.STL)
	}
	if len(res.Visuals) != 1 || res.Visuals[0].MIMEType != "image/png" {
		t.Fatalf("expected 1 rendered 3D PNG preview, got: %d", len(res.Visuals))
	}
	img, err := png.Decode(bytes.NewReader(res.Visuals[0].Data))
	if err != nil || img.Bounds().Dx() != 512 || img.Bounds().Dy() != 512 {
		t.Fatalf("expected valid 512x512 PNG preview, err=%v", err)
	}
	if !strings.Contains(res.Markdown, "20.00 × 10.00 × 15.00") {
		t.Fatalf("expected dimensions in Markdown summary, got:\n%s", res.Markdown)
	}
}

func TestDOCXAndHTMLReduceCleanlyToMarkdown(t *testing.T) {
	// Build a minimal valid DOCX ZIP in memory.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Gentoo Kernel Tuning Guide</w:t></w:r></w:p><w:p><w:r><w:t>Enable CONFIG_WIREGUARD=y for split-tunnel VPN routing.</w:t></w:r></w:p></w:body></w:document>`))
	_ = zw.Close()

	res, err := Process(context.Background(), "tuning.docx", buf.Bytes(), PolicyAuto, false)
	if err != nil {
		t.Fatalf("Process DOCX failed: %v", err)
	}
	if res.StorageMode != PolicyReduced || res.KeepOriginal {
		t.Fatalf("expected reduced storage mode for text DOCX, got: %+v", res)
	}
	if !strings.Contains(res.Markdown, "CONFIG_WIREGUARD=y") {
		t.Fatalf("expected extracted DOCX text, got:\n%s", res.Markdown)
	}

	htmlRes, err := Process(context.Background(), "handbook.html", []byte(`<html><body><h1>AMD64 Handbook</h1><p>Use emerge --ask to install packages.</p></body></html>`), PolicyAuto, false)
	if err != nil {
		t.Fatalf("Process HTML failed: %v", err)
	}
	if htmlRes.StorageMode != PolicyReduced || !strings.Contains(htmlRes.Markdown, "AMD64 Handbook") || !strings.Contains(htmlRes.Markdown, "emerge --ask") {
		t.Fatalf("unexpected HTML reduction: %+v", htmlRes)
	}
}

func TestArchiveUnpackMixedHardwareBundle(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, content string) {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(content))
	}
	add("esp32-kit/README.md", "# ESP32 Sensor Kit\nPinout and firmware guide.")
	add("esp32-kit/src/main.cpp", "#include <Arduino.h>\nvoid setup() {}")
	add("esp32-kit/case/enclosure.stl", "solid box\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 10 0 0\nvertex 10 10 0\nendloop\nendfacet\nendsolid box\n")
	add("__MACOSX/esp32-kit/._README.md", "junk")
	add("esp32-kit/firmware.bin", "\x00\x01\x02binary")
	_ = zw.Close()

	members, skipped, err := ExtractArchive(context.Background(), "esp32-kit.zip", buf.Bytes())
	if err != nil {
		t.Fatalf("ExtractArchive failed: %v", err)
	}
	if len(members) != 3 || skipped != 2 {
		t.Fatalf("expected 3 supported members & 2 skipped, got members=%d skipped=%d", len(members), skipped)
	}
}
