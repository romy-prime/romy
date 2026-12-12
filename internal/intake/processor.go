package intake

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	PolicyAuto    = "auto"
	PolicyVivid   = "vivid"
	PolicyReduced = "reduced"
)

// VisualFrame represents one extracted image, PDF figure/page, or 3D STL
// isometric render ready for WebP preview storage and Vision LLM 2nd-pass OCR/captioning.
type VisualFrame struct {
	Label    string // e.g. "Image", "PDF Figure 1", "PDF Page 1", "3D Isometric Preview"
	Filename string
	MIMEType string // image/png, image/jpeg, image/webp
	Data     []byte
}

// ProcessedFile is the structured Pass-1 output of ingesting one arbitrary file.
type ProcessedFile struct {
	Filename      string
	Title         string
	Ext           string
	Category      string // text, document, ebook, pdf, image, mesh3d
	StorageMode   string // vivid, reduced
	OriginalBytes int64
	ReducedBytes  int64
	Markdown      string
	Extractor     string
	KeepOriginal  bool
	Visuals       []VisualFrame
	STL           *STLAnalysis
	Notes         []string
}

// Process converts a single uploaded file into clean Markdown text, decides its
// vivid-vs-reduced storage mode, and extracts visual frames for Vision 2nd Pass.
func Process(ctx context.Context, filename string, raw []byte, storagePolicy string, extractVisuals bool) (ProcessedFile, error) {
	if len(raw) == 0 {
		return ProcessedFile{}, errors.New("uploaded file is empty")
	}
	baseName := filepath.Base(strings.TrimSpace(filename))
	if baseName == "" || baseName == "." || baseName == "/" {
		baseName = "document.txt"
	}
	ext := strings.ToLower(filepath.Ext(baseName))
	title := strings.TrimSpace(strings.TrimSuffix(baseName, filepath.Ext(baseName)))
	if title == "" {
		title = baseName
	}

	policy := strings.ToLower(strings.TrimSpace(storagePolicy))
	if policy != PolicyVivid && policy != PolicyReduced {
		policy = PolicyAuto
	}

	out := ProcessedFile{
		Filename:      baseName,
		Title:         title,
		Ext:           ext,
		OriginalBytes: int64(len(raw)),
	}

	switch ext {
	case ".stl":
		out.Category = "mesh3d"
		out.StorageMode = decideMode(policy, PolicyVivid)
		out.KeepOriginal = out.StorageMode == PolicyVivid
		analysis, err := ParseAndRenderSTL(raw)
		if err != nil {
			return out, fmt.Errorf("parse STL %s: %w", baseName, err)
		}
		out.STL = &analysis
		out.Markdown = analysis.MarkdownSummary(baseName)
		out.Extractor = "builtin-stl-3d"
		if len(analysis.PreviewPNG) > 0 {
			out.Visuals = append(out.Visuals, VisualFrame{
				Label:    "3D Isometric Preview",
				Filename: title + "-preview.png",
				MIMEType: "image/png",
				Data:     analysis.PreviewPNG,
			})
		}

	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".tif", ".tiff", ".svg":
		out.Category = "image"
		out.StorageMode = decideMode(policy, PolicyVivid)
		out.KeepOriginal = out.StorageMode == PolicyVivid
		out.Extractor = "vivid-image"
		mime := guessImageMIME(ext)
		imgBytes := raw
		if ext == ".svg" || ext == ".bmp" || ext == ".tif" || ext == ".tiff" {
			if pngBytes, err := convertImageToPNG(ctx, raw, ext); err == nil && len(pngBytes) > 0 {
				imgBytes = pngBytes
				mime = "image/png"
			}
		}
		out.Visuals = append(out.Visuals, VisualFrame{
			Label:    "Original Image",
			Filename: baseName,
			MIMEType: mime,
			Data:     imgBytes,
		})
		out.Markdown = fmt.Sprintf("# Visual Asset: %s\n\n- **Filename:** %s\n- **Format:** %s (%d bytes)\n- **Storage Mode:** %s\n",
			title, baseName, strings.TrimPrefix(ext, "."), len(raw), out.StorageMode)

	case ".pdf":
		out.Category = "pdf"
		out.StorageMode = decideMode(policy, PolicyVivid)
		out.KeepOriginal = out.StorageMode == PolicyVivid
		text, toolUsed, visuals, notes, err := processPDF(ctx, baseName, raw, extractVisuals)
		if err != nil {
			return out, err
		}
		out.Extractor = toolUsed
		out.Visuals = visuals
		out.Notes = append(out.Notes, notes...)
		if strings.TrimSpace(text) == "" {
			text = fmt.Sprintf("# PDF Document: %s\n\n*(No selectable text layer detected; %d visual page/figure preview(s) extracted for Vision analysis.)*\n", title, len(visuals))
		}
		out.Markdown = text

	case ".docx", ".odt", ".rtf", ".rst":
		out.Category = "document"
		out.StorageMode = decideMode(policy, PolicyReduced)
		out.KeepOriginal = out.StorageMode == PolicyVivid
		text, toolUsed, err := processOfficeOrPandoc(ctx, baseName, ext, raw)
		if err != nil {
			return out, err
		}
		out.Extractor = toolUsed
		out.Markdown = text

	case ".doc":
		out.Category = "document"
		out.StorageMode = decideMode(policy, PolicyReduced)
		out.KeepOriginal = out.StorageMode == PolicyVivid
		text, toolUsed, err := processLegacyDoc(ctx, baseName, raw)
		if err != nil {
			return out, err
		}
		out.Extractor = toolUsed
		out.Markdown = text

	case ".epub", ".mobi", ".azw3":
		out.Category = "ebook"
		out.StorageMode = decideMode(policy, PolicyReduced)
		out.KeepOriginal = out.StorageMode == PolicyVivid
		text, toolUsed, err := processEbook(ctx, baseName, ext, raw)
		if err != nil {
			return out, err
		}
		out.Extractor = toolUsed
		out.Markdown = text

	case ".html", ".htm":
		out.Category = "document"
		out.StorageMode = decideMode(policy, PolicyReduced)
		out.KeepOriginal = out.StorageMode == PolicyVivid
		text, toolUsed := processHTML(ctx, raw)
		out.Extractor = toolUsed
		out.Markdown = text

	default:
		// Plain text, Markdown, code, config, CSV, JSON, YAML, etc.
		out.Category = "text"
		out.StorageMode = decideMode(policy, PolicyReduced)
		out.KeepOriginal = out.StorageMode == PolicyVivid
		out.Extractor = "direct-utf8"
		out.Markdown = cleanText(string(raw))
	}

	out.Markdown = cleanText(out.Markdown)
	out.ReducedBytes = int64(len(out.Markdown))
	return out, nil
}

func decideMode(policy, defaultMode string) string {
	switch policy {
	case PolicyVivid:
		return PolicyVivid
	case PolicyReduced:
		return PolicyReduced
	default:
		return defaultMode
	}
}

func guessImageMIME(ext string) string {
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	default:
		return "image/png"
	}
}

func convertImageToPNG(ctx context.Context, raw []byte, ext string) ([]byte, error) {
	bin := findExecutable("convert", "magick")
	if bin == "" {
		return nil, errors.New("imagemagick not installed")
	}
	dir, err := os.MkdirTemp("", "romy-img-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	inPath := filepath.Join(dir, "in"+ext)
	outPath := filepath.Join(dir, "out.png")
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(cctx, bin, inPath, outPath).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("convert image: %s", strings.TrimSpace(string(out)))
	}
	return os.ReadFile(outPath)
}

// ConvertToWebP converts PNG/JPEG bytes into compact WebP for fast UI thumbnails
// using host cwebp (returns original bytes & mime cleanly if cwebp is absent).
func ConvertToWebP(ctx context.Context, raw []byte, origMIME string) ([]byte, string) {
	if strings.EqualFold(origMIME, "image/webp") {
		return raw, "image/webp"
	}
	bin := findExecutable("cwebp")
	if bin == "" {
		return raw, origMIME
	}
	dir, err := os.MkdirTemp("", "romy-webp-*")
	if err != nil {
		return raw, origMIME
	}
	defer os.RemoveAll(dir)
	ext := ".png"
	if strings.Contains(strings.ToLower(origMIME), "jpeg") {
		ext = ".jpg"
	}
	inPath := filepath.Join(dir, "in"+ext)
	outPath := filepath.Join(dir, "out.webp")
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return raw, origMIME
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := exec.CommandContext(cctx, bin, "-q", "82", "-resize", "1024", "0", inPath, "-o", outPath).Run(); err != nil {
		return raw, origMIME
	}
	wb, err := os.ReadFile(outPath)
	if err != nil || len(wb) == 0 {
		return raw, origMIME
	}
	return wb, "image/webp"
}

func processPDF(ctx context.Context, baseName string, raw []byte, extractVisuals bool) (string, string, []VisualFrame, []string, error) {
	dir, err := os.MkdirTemp("", "romy-pdf-*")
	if err != nil {
		return "", "", nil, nil, err
	}
	defer os.RemoveAll(dir)
	pdfPath := filepath.Join(dir, "input.pdf")
	if err := os.WriteFile(pdfPath, raw, 0o600); err != nil {
		return "", "", nil, nil, err
	}

	var text string
	var toolUsed string
	var notes []string

	if bin := findExecutable("pdftotext"); bin != "" {
		cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		out, err := exec.CommandContext(cctx, bin, "-layout", pdfPath, "-").Output()
		cancel()
		if err == nil {
			text = cleanText(string(out))
			toolUsed = "pdftotext"
		}
	}
	if strings.TrimSpace(text) == "" {
		if bin := findExecutable("mutool"); bin != "" {
			txtPath := filepath.Join(dir, "out.txt")
			cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			err := exec.CommandContext(cctx, bin, "convert", "-F", "text", "-o", txtPath, pdfPath).Run()
			cancel()
			if err == nil {
				if b, rErr := os.ReadFile(txtPath); rErr == nil {
					text = cleanText(string(b))
					toolUsed = "mutool"
				}
			}
		}
	}
	if toolUsed == "" {
		return "", "", nil, nil, errors.New("no PDF extractor available (install poppler or mupdf)")
	}

	var visuals []VisualFrame
	if extractVisuals {
		const maxVisuals = 6
		imgDir := filepath.Join(dir, "imgs")
		_ = os.MkdirAll(imgDir, 0o700)

		// 1. Try extracting embedded figures/photos directly with pdfimages.
		if bin := findExecutable("pdfimages"); bin != "" {
			cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
			_ = exec.CommandContext(cctx, bin, "-png", pdfPath, filepath.Join(imgDir, "fig")).Run()
			cancel()
			entries, _ := os.ReadDir(imgDir)
			sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
			for _, e := range entries {
				if len(visuals) >= maxVisuals {
					break
				}
				if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
					continue
				}
				p := filepath.Join(imgDir, e.Name())
				info, sErr := os.Stat(p)
				// Skip tiny decorative bullets/spacers (< 8 KiB).
				if sErr != nil || info.Size() < 8*1024 || info.Size() > 8*1024*1024 {
					continue
				}
				if data, rErr := os.ReadFile(p); rErr == nil && len(data) > 0 {
					visuals = append(visuals, VisualFrame{
						Label:    fmt.Sprintf("PDF Figure %d", len(visuals)+1),
						Filename: fmt.Sprintf("%s-fig-%d.png", strings.TrimSuffix(baseName, ".pdf"), len(visuals)+1),
						MIMEType: "image/png",
						Data:     data,
					})
				}
			}
		}

		// 2. If no embedded figures found (e.g. vector diagrams or scanned PDF), render first 4 pages.
		if len(visuals) == 0 {
			pageDir := filepath.Join(dir, "pages")
			_ = os.MkdirAll(pageDir, 0o700)
			if bin := findExecutable("pdftoppm"); bin != "" {
				cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
				_ = exec.CommandContext(cctx, bin, "-png", "-r", "120", "-f", "1", "-l", "4", pdfPath, filepath.Join(pageDir, "page")).Run()
				cancel()
			} else if bin := findExecutable("mutool"); bin != "" {
				cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
				_ = exec.CommandContext(cctx, bin, "convert", "-F", "png", "-O", "resolution=120", "-o", filepath.Join(pageDir, "page-%d.png"), pdfPath, "1-4").Run()
				cancel()
			}
			entries, _ := os.ReadDir(pageDir)
			sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
			for _, e := range entries {
				if len(visuals) >= 4 {
					break
				}
				if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
					continue
				}
				if data, rErr := os.ReadFile(filepath.Join(pageDir, e.Name())); rErr == nil && len(data) > 0 {
					visuals = append(visuals, VisualFrame{
						Label:    fmt.Sprintf("PDF Page %d", len(visuals)+1),
						Filename: fmt.Sprintf("%s-page-%d.png", strings.TrimSuffix(baseName, ".pdf"), len(visuals)+1),
						MIMEType: "image/png",
						Data:     data,
					})
				}
			}
		}
		if len(visuals) > 0 {
			notes = append(notes, fmt.Sprintf("Extracted %d visual figure/page preview(s) from PDF.", len(visuals)))
		}
	}

	return text, toolUsed, visuals, notes, nil
}

func processOfficeOrPandoc(ctx context.Context, baseName, ext string, raw []byte) (string, string, error) {
	if bin := findExecutable("pandoc"); bin != "" {
		dir, err := os.MkdirTemp("", "romy-pandoc-*")
		if err == nil {
			defer os.RemoveAll(dir)
			inPath := filepath.Join(dir, "in"+ext)
			if wErr := os.WriteFile(inPath, raw, 0o600); wErr == nil {
				cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
				out, pErr := exec.CommandContext(cctx, bin, inPath, "-t", "gfm", "--wrap=none").Output()
				cancel()
				if pErr == nil && len(bytes.TrimSpace(out)) > 0 {
					return cleanText(string(out)), "pandoc", nil
				}
			}
		}
	}
	if ext == ".docx" {
		if text, err := extractDOCXPureGo(raw); err == nil && strings.TrimSpace(text) != "" {
			return text, "builtin-docx-xml", nil
		}
	}
	if text, tool, err := convertViaLibreOffice(ctx, ext, raw); err == nil && strings.TrimSpace(text) != "" {
		return text, tool, nil
	}
	return "", "", fmt.Errorf("could not convert %s (install pandoc or libreoffice)", baseName)
}

func processLegacyDoc(ctx context.Context, baseName string, raw []byte) (string, string, error) {
	if text, tool, err := convertViaLibreOffice(ctx, ".doc", raw); err == nil && strings.TrimSpace(text) != "" {
		return text, tool, nil
	}
	if bin := findExecutable("antiword"); bin != "" {
		dir, err := os.MkdirTemp("", "romy-doc-*")
		if err == nil {
			defer os.RemoveAll(dir)
			inPath := filepath.Join(dir, "in.doc")
			if os.WriteFile(inPath, raw, 0o600) == nil {
				cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				out, err := exec.CommandContext(cctx, bin, inPath).Output()
				cancel()
				if err == nil && len(bytes.TrimSpace(out)) > 0 {
					return cleanText(string(out)), "antiword", nil
				}
			}
		}
	}
	return "", "", fmt.Errorf("could not convert legacy .doc file %s (install libreoffice or antiword)", baseName)
}

func processEbook(ctx context.Context, baseName, ext string, raw []byte) (string, string, error) {
	// 1. For EPUB, pandoc yields clean Markdown with chapter headings.
	if ext == ".epub" {
		if bin := findExecutable("pandoc"); bin != "" {
			dir, err := os.MkdirTemp("", "romy-epub-*")
			if err == nil {
				defer os.RemoveAll(dir)
				inPath := filepath.Join(dir, "book.epub")
				if os.WriteFile(inPath, raw, 0o600) == nil {
					cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
					out, err := exec.CommandContext(cctx, bin, "-f", "epub", "-t", "gfm", "--wrap=none", inPath).Output()
					cancel()
					if err == nil && len(bytes.TrimSpace(out)) > 0 {
						return cleanText(string(out)), "pandoc-epub", nil
					}
				}
			}
		}
	}

	// 2. Calibre ebook-convert supports .mobi, .azw3, .epub cleanly if installed.
	if bin := findExecutable("ebook-convert"); bin != "" {
		dir, err := os.MkdirTemp("", "romy-calibre-*")
		if err == nil {
			defer os.RemoveAll(dir)
			inPath := filepath.Join(dir, "book"+ext)
			outPath := filepath.Join(dir, "book.txt")
			if os.WriteFile(inPath, raw, 0o600) == nil {
				cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
				err := exec.CommandContext(cctx, bin, inPath, outPath, "--txt-output-formatting=markdown").Run()
				cancel()
				if err == nil {
					if b, rErr := os.ReadFile(outPath); rErr == nil && len(bytes.TrimSpace(b)) > 0 {
						return cleanText(string(b)), "ebook-convert", nil
					}
				}
			}
		}
	}

	// 3. MuPDF mutool handles .epub and .mobi directly!
	if bin := findExecutable("mutool"); bin != "" {
		dir, err := os.MkdirTemp("", "romy-mutool-*")
		if err == nil {
			defer os.RemoveAll(dir)
			inPath := filepath.Join(dir, "book"+ext)
			outPath := filepath.Join(dir, "book.txt")
			if os.WriteFile(inPath, raw, 0o600) == nil {
				cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
				err := exec.CommandContext(cctx, bin, "convert", "-F", "text", "-o", outPath, inPath).Run()
				cancel()
				if err == nil {
					if b, rErr := os.ReadFile(outPath); rErr == nil && len(bytes.TrimSpace(b)) > 0 {
						return cleanText(string(b)), "mutool", nil
					}
				}
			}
		}
	}

	// 4. Pure-Go EPUB ZIP fallback.
	if ext == ".epub" {
		if text, err := extractEPUBPureGo(raw); err == nil && strings.TrimSpace(text) != "" {
			return text, "builtin-epub-zip", nil
		}
	}
	return "", "", fmt.Errorf("could not extract e-book %s (install pandoc, mupdf, or calibre)", baseName)
}

func convertViaLibreOffice(ctx context.Context, ext string, raw []byte) (string, string, error) {
	bin := findExecutable("libreoffice", "soffice")
	if bin == "" {
		return "", "", errors.New("libreoffice not installed")
	}
	dir, err := os.MkdirTemp("", "romy-lo-*")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(dir)
	inPath := filepath.Join(dir, "doc"+ext)
	profileDir := filepath.Join(dir, "profile")
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return "", "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin,
		"--headless", "--nologo", "--nofirststartwizard",
		"-env:UserInstallation=file://"+profileDir,
		"--convert-to", "html", "--outdir", dir, inPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", "", fmt.Errorf("libreoffice: %s", strings.TrimSpace(string(out)))
	}
	htmlBytes, err := os.ReadFile(filepath.Join(dir, "doc.html"))
	if err != nil {
		return "", "", err
	}
	md, _ := processHTML(ctx, htmlBytes)
	return md, "libreoffice", nil
}

func processHTML(ctx context.Context, raw []byte) (string, string) {
	if bin := findExecutable("pandoc"); bin != "" {
		dir, err := os.MkdirTemp("", "romy-html-*")
		if err == nil {
			defer os.RemoveAll(dir)
			inPath := filepath.Join(dir, "page.html")
			if os.WriteFile(inPath, raw, 0o600) == nil {
				cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				out, err := exec.CommandContext(cctx, bin, "-f", "html", "-t", "gfm", "--wrap=none", inPath).Output()
				cancel()
				if err == nil && len(bytes.TrimSpace(out)) > 0 {
					return cleanText(string(out)), "pandoc-html"
				}
			}
		}
	}
	return stripHTMLToMarkdown(string(raw)), "builtin-html"
}

func extractDOCXPureGo(raw []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", err
	}
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			defer rc.Close()
			dec := xml.NewDecoder(rc)
			var b strings.Builder
			for {
				tok, err := dec.Token()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					return "", err
				}
				switch t := tok.(type) {
				case xml.StartElement:
					if t.Name.Local == "p" {
						b.WriteString("\n")
					} else if t.Name.Local == "tab" {
						b.WriteString("\t")
					}
				case xml.CharData:
					b.Write(t)
				}
			}
			return cleanText(b.String()), nil
		}
	}
	return "", errors.New("word/document.xml not found in DOCX")
}

func extractEPUBPureGo(raw []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", err
	}
	var chapters []*zip.File
	for _, f := range zr.File {
		low := strings.ToLower(f.Name)
		if strings.HasSuffix(low, ".xhtml") || strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".htm") {
			chapters = append(chapters, f)
		}
	}
	sort.Slice(chapters, func(i, j int) bool { return chapters[i].Name < chapters[j].Name })
	var out strings.Builder
	for _, f := range chapters {
		rc, err := f.Open()
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(rc, 4*1024*1024))
		_ = rc.Close()
		txt := stripHTMLToMarkdown(string(data))
		if txt != "" {
			out.WriteString(txt)
			out.WriteString("\n\n")
		}
	}
	return cleanText(out.String()), nil
}

var (
	reStripHTMLBlocks = regexp.MustCompile(`(?is)<(script|style|noscript|svg|nav|footer|aside)[^>]*>.*?</(script|style|noscript|svg|nav|footer|aside)>`)
	reHTMLHeading     = regexp.MustCompile(`(?is)<h([1-4])[^>]*>(.*?)</h[1-4]>`)
	reHTMLBreak       = regexp.MustCompile(`(?i)</?(p|div|li|tr|br|pre|blockquote|section|article|hr)[^>]*>`)
	reHTMLTags        = regexp.MustCompile(`(?s)<[^>]*>`)
)

func stripHTMLToMarkdown(s string) string {
	s = reStripHTMLBlocks.ReplaceAllString(s, "\n")
	s = reHTMLHeading.ReplaceAllStringFunc(s, func(match string) string {
		sub := reHTMLHeading.FindStringSubmatch(match)
		if len(sub) != 3 {
			return "\n"
		}
		hashes := strings.Repeat("#", max(1, min(4, int(sub[1][0]-'0'))))
		clean := strings.Join(strings.Fields(html.UnescapeString(reHTMLTags.ReplaceAllString(sub[2], " "))), " ")
		if clean == "" {
			return "\n"
		}
		return "\n\n" + hashes + " " + clean + "\n\n"
	})
	s = reHTMLBreak.ReplaceAllString(s, "\n")
	s = reHTMLTags.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return cleanText(s)
}

func cleanText(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	raw = strings.ReplaceAll(raw, "\f", "\n\n")
	lines := strings.Split(raw, "\n")
	out := make([]string, 0, len(lines))
	blanks := 0
	for _, ln := range lines {
		t := strings.TrimRight(ln, " \t")
		if strings.TrimSpace(t) == "" {
			blanks++
			if blanks <= 1 {
				out = append(out, "")
			}
			continue
		}
		blanks = 0
		out = append(out, t)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
