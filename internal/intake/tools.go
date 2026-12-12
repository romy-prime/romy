// Package intake implements Romy's Universal "Vivid" Multi-Format Knowledge
// Intake pipeline: converting Markdown, HTML, PDF, EPUB, MOBI, DOCX, DOC, ODT,
// RTF, images, and 3D STL meshes into clean, searchable romy-know documents
// with an automatic vivid-vs-reduced storage policy and visual preview extraction
// for Romy's Vision Model 2nd Pass.
package intake

import (
	"os/exec"
	"strings"
)

// ToolCapabilities describes which local document, e-book, PDF, and image tools
// are currently available on the host workstation.
type ToolCapabilities struct {
	Pandoc             bool     `json:"pandoc"`
	PDFToText          bool     `json:"pdftotext"`
	PDFImages          bool     `json:"pdfimages"`
	PDFToPPM           bool     `json:"pdftoppm"`
	MuTool             bool     `json:"mutool"`
	EbookConvert       bool     `json:"ebook_convert"`
	LibreOffice        bool     `json:"libreoffice"`
	CWebP              bool     `json:"cwebp"`
	ImageMagick        bool     `json:"imagemagick"`
	STLBuiltin         bool     `json:"stl_builtin"`
	ArchivesBuiltin    bool     `json:"archives_builtin"`
	SevenZip           bool     `json:"seven_zip"`
	SupportedFormats   []string `json:"supported_formats"`
	VisionModel        string   `json:"vision_model,omitempty"`
	VisionBackendID    string   `json:"vision_backend_id,omitempty"`
	VisionAvailable    bool     `json:"vision_available"`
}

// DetectCapabilities probes installed CLI converters on the host without
// failing if optional tools are absent.
func DetectCapabilities() ToolCapabilities {
	has := func(names ...string) bool {
		for _, n := range names {
			if _, err := exec.LookPath(n); err == nil {
				return true
			}
		}
		return false
	}

	caps := ToolCapabilities{
		Pandoc:       has("pandoc"),
		PDFToText:    has("pdftotext"),
		PDFImages:    has("pdfimages"),
		PDFToPPM:     has("pdftoppm"),
		MuTool:       has("mutool"),
		EbookConvert: has("ebook-convert"),
		LibreOffice:  has("libreoffice", "soffice"),
		CWebP:           has("cwebp"),
		ImageMagick:     has("convert", "magick"),
		STLBuiltin:      true,
		ArchivesBuiltin: true,
		SevenZip:        has("7z", "7za"),
	}

	formats := []string{".md", ".txt", ".html", ".docx", ".epub", ".stl", ".png", ".jpg", ".webp", ".gif", ".zip", ".tar.gz", ".tar.xz"}
	if caps.SevenZip {
		formats = append(formats, ".7z")
	}
	if caps.PDFToText || caps.MuTool {
		formats = append(formats, ".pdf")
	}
	if caps.MuTool || caps.EbookConvert {
		formats = append(formats, ".mobi", ".azw3")
	}
	if caps.Pandoc || caps.LibreOffice {
		formats = append(formats, ".odt", ".rtf", ".rst")
	}
	if caps.LibreOffice {
		formats = append(formats, ".doc")
	}
	caps.SupportedFormats = formats
	return caps
}

func findExecutable(names ...string) string {
	for _, n := range names {
		if p, err := exec.LookPath(strings.TrimSpace(n)); err == nil && p != "" {
			return p
		}
	}
	return ""
}
