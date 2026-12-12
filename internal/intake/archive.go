package intake

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	MaxArchiveFiles      = 150
	MaxArchiveMemberSize = 32 * 1024 * 1024  // 32 MiB per member
	MaxArchiveTotalSize  = 128 * 1024 * 1024 // 128 MiB total uncompressed
)

// ArchiveMember is one safe, supported file unpacked from an archive bundle.
type ArchiveMember struct {
	RelPath string
	Data    []byte
}

// IsArchiveFilename reports whether a filename is a supported archive bundle.
func IsArchiveFilename(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	for _, sfx := range []string{
		".zip", ".tar", ".tar.gz", ".tgz", ".tar.bz2", ".tbz2",
		".tar.xz", ".txz", ".tar.zst", ".tzst", ".7z",
	} {
		if strings.HasSuffix(low, sfx) {
			return true
		}
	}
	return false
}

// ArchiveBaseName strips compound archive extensions like .tar.gz cleanly.
func ArchiveBaseName(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	low := strings.ToLower(base)
	for _, sfx := range []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst", ".tgz", ".tbz2", ".txz", ".tzst", ".zip", ".tar", ".7z"} {
		if strings.HasSuffix(low, sfx) {
			return strings.TrimSpace(base[:len(base)-len(sfx)])
		}
	}
	return strings.TrimSuffix(base, filepath.Ext(base))
}

var supportedArchiveMemberExts = map[string]bool{
	// Docs & e-books
	".md": true, ".markdown": true, ".txt": true, ".rst": true, ".org": true,
	".html": true, ".htm": true, ".pdf": true, ".epub": true, ".mobi": true, ".azw3": true,
	".docx": true, ".doc": true, ".odt": true, ".rtf": true,
	// Vivid images & 3D meshes
	".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true,
	".bmp": true, ".tif": true, ".tiff": true, ".svg": true,
	".stl": true, ".scad": true,
	// Hardware / Electronics / Software source & configs
	".c": true, ".h": true, ".cpp": true, ".cc": true, ".hpp": true, ".ino": true,
	".go": true, ".py": true, ".rs": true, ".js": true, ".ts": true, ".sh": true,
	".ebuild": true, ".cmake": true, ".mk": true, ".sql": true, ".css": true,
	".json": true, ".yaml": true, ".yml": true, ".toml": true, ".ini": true,
	".conf": true, ".cfg": true, ".csv": true, ".tsv": true, ".xml": true,
	".kicad_sch": true, ".kicad_pro": true, ".sch": true,
}

// IsSupportedArchiveMember reports whether an unpacked archive entry should be
// ingested into romy-know (filtering out binary executables, build artifacts,
// and OS metadata).
func IsSupportedArchiveMember(relPath string) bool {
	norm := strings.ReplaceAll(relPath, "\\", "/")
	parts := strings.Split(norm, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		lseg := strings.ToLower(seg)
		if lseg == "__macosx" || lseg == ".git" || lseg == "node_modules" || lseg == "__pycache__" || lseg == ".venv" || lseg == "target" {
			return false
		}
		if strings.HasPrefix(seg, "._") || lseg == ".ds_store" || lseg == "thumbs.db" {
			return false
		}
	}
	base := path.Base(norm)
	ext := strings.ToLower(path.Ext(base))
	if supportedArchiveMemberExts[ext] {
		return true
	}
	// Accept common extensionless text/build files.
	switch strings.ToLower(base) {
	case "readme", "license", "makefile", "cmakelists.txt", "dockerfile", "kconfig":
		return true
	}
	return false
}

func cleanArchiveRelPath(raw string) (string, bool) {
	p := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	p = strings.TrimLeft(p, "/")
	cleaned := path.Clean(p)
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", false
	}
	return cleaned, true
}

// ExtractArchive safely unpacks a .zip, .tar, .tar.gz/.tgz, .tar.bz2/.tbz2,
// .tar.xz/.txz, .tar.zst, or .7z archive in memory/tempdir with strict zip-slip,
// symlink, file-count, and uncompressed-size limits.
func ExtractArchive(ctx context.Context, filename string, raw []byte) ([]ArchiveMember, int, error) {
	low := strings.ToLower(strings.TrimSpace(filename))
	switch {
	case strings.HasSuffix(low, ".zip"):
		return extractZIP(raw)
	case strings.HasSuffix(low, ".tar"):
		return extractTarStream(bytes.NewReader(raw))
	case strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz"):
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, 0, fmt.Errorf("open gzip archive: %w", err)
		}
		defer gz.Close()
		return extractTarStream(gz)
	case strings.HasSuffix(low, ".tar.bz2") || strings.HasSuffix(low, ".tbz2"):
		return extractTarStream(bzip2.NewReader(bytes.NewReader(raw)))
	case strings.HasSuffix(low, ".tar.xz") || strings.HasSuffix(low, ".txz") || strings.HasSuffix(low, ".tar.zst") || strings.HasSuffix(low, ".tzst"):
		return extractViaSystemTar(ctx, filename, raw)
	case strings.HasSuffix(low, ".7z"):
		return extractVia7z(ctx, raw)
	default:
		return nil, 0, fmt.Errorf("unsupported archive format %q", filename)
	}
}

func extractZIP(raw []byte) ([]ArchiveMember, int, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, 0, fmt.Errorf("open zip archive: %w", err)
	}
	var out []ArchiveMember
	skipped := 0
	var totalBytes int64

	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		rel, ok := cleanArchiveRelPath(f.Name)
		if !ok || !IsSupportedArchiveMember(rel) {
			skipped++
			continue
		}
		if len(out) >= MaxArchiveFiles {
			skipped++
			continue
		}
		if f.UncompressedSize64 > MaxArchiveMemberSize || totalBytes+int64(f.UncompressedSize64) > MaxArchiveTotalSize {
			skipped++
			continue
		}
		rc, err := f.Open()
		if err != nil {
			skipped++
			continue
		}
		data, rErr := io.ReadAll(io.LimitReader(rc, MaxArchiveMemberSize+1))
		_ = rc.Close()
		if rErr != nil || len(data) == 0 || len(data) > MaxArchiveMemberSize {
			skipped++
			continue
		}
		totalBytes += int64(len(data))
		if totalBytes > MaxArchiveTotalSize {
			skipped++
			break
		}
		out = append(out, ArchiveMember{RelPath: rel, Data: data})
	}
	return out, skipped, nil
}

func extractTarStream(r io.Reader) ([]ArchiveMember, int, error) {
	tr := tar.NewReader(r)
	var out []ArchiveMember
	skipped := 0
	var totalBytes int64

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, skipped, fmt.Errorf("read tar entry: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		rel, ok := cleanArchiveRelPath(hdr.Name)
		if !ok || !IsSupportedArchiveMember(rel) {
			skipped++
			continue
		}
		if len(out) >= MaxArchiveFiles || hdr.Size <= 0 || hdr.Size > MaxArchiveMemberSize {
			skipped++
			continue
		}
		if totalBytes+hdr.Size > MaxArchiveTotalSize {
			skipped++
			continue
		}
		data, rErr := io.ReadAll(io.LimitReader(tr, MaxArchiveMemberSize+1))
		if rErr != nil || len(data) == 0 || len(data) > MaxArchiveMemberSize {
			skipped++
			continue
		}
		totalBytes += int64(len(data))
		out = append(out, ArchiveMember{RelPath: rel, Data: data})
	}
	return out, skipped, nil
}

func extractViaSystemTar(ctx context.Context, filename string, raw []byte) ([]ArchiveMember, int, error) {
	tarBin := findExecutable("tar")
	if tarBin == "" {
		return nil, 0, errors.New("tar binary not found on host")
	}
	dir, err := os.MkdirTemp("", "romy-tar-*")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(dir)

	inPath := filepath.Join(dir, filepath.Base(filename))
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return nil, 0, err
	}
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return nil, 0, err
	}
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(cctx, tarBin, "--no-same-owner", "--no-same-permissions", "-xf", inPath, "-C", outDir).CombinedOutput(); err != nil {
		return nil, 0, fmt.Errorf("extract tar archive: %s", strings.TrimSpace(string(out)))
	}
	return collectExtractedDir(outDir)
}

func extractVia7z(ctx context.Context, raw []byte) ([]ArchiveMember, int, error) {
	bin := findExecutable("7z", "7za")
	if bin == "" {
		return nil, 0, errors.New("7z is not installed (install app-arch/7zip or app-arch/p7zip)")
	}
	dir, err := os.MkdirTemp("", "romy-7z-*")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(dir)

	inPath := filepath.Join(dir, "bundle.7z")
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return nil, 0, err
	}
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return nil, 0, err
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(cctx, bin, "x", "-y", "-bd", "-o"+outDir, inPath).CombinedOutput(); err != nil {
		return nil, 0, fmt.Errorf("extract 7z archive: %s", strings.TrimSpace(string(out)))
	}
	return collectExtractedDir(outDir)
}

func collectExtractedDir(outDir string) ([]ArchiveMember, int, error) {
	var out []ArchiveMember
	skipped := 0
	var totalBytes int64
	_ = filepath.WalkDir(outDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		// Never follow symlinks inside untrusted archives!
		if d.Type()&os.ModeSymlink != 0 {
			skipped++
			return nil
		}
		rel, rErr := filepath.Rel(outDir, p)
		if rErr != nil {
			skipped++
			return nil
		}
		cleanRel, ok := cleanArchiveRelPath(rel)
		if !ok || !IsSupportedArchiveMember(cleanRel) {
			skipped++
			return nil
		}
		if len(out) >= MaxArchiveFiles {
			skipped++
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil || info.Size() <= 0 || info.Size() > MaxArchiveMemberSize || totalBytes+info.Size() > MaxArchiveTotalSize {
			skipped++
			return nil
		}
		data, readErr := os.ReadFile(p)
		if readErr != nil || len(data) == 0 {
			skipped++
			return nil
		}
		totalBytes += int64(len(data))
		out = append(out, ArchiveMember{RelPath: cleanRel, Data: data})
		return nil
	})
	return out, skipped, nil
}
