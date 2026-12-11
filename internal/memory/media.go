package memory

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// MediaStore handles modality-preserving media storage: it retains the original
// visual asset safely while producing an appropriately sized WebP representation
// for fast retrieval alongside structured visual metadata.
type MediaStore struct {
	warmDir  string
	maxEdge  int
	quality  int
	cwebpBin string
	ffmpeg   string
}

func NewMediaStore(warmDir string, maxEdge, quality int) *MediaStore {
	if maxEdge <= 0 {
		maxEdge = 1280
	}
	if quality <= 0 || quality > 100 {
		quality = 82
	}
	cwebpBin, _ := exec.LookPath("cwebp")
	ffmpegBin, _ := exec.LookPath("ffmpeg")
	return &MediaStore{
		warmDir:  warmDir,
		maxEdge:  maxEdge,
		quality:  quality,
		cwebpBin: cwebpBin,
		ffmpeg:   ffmpegBin,
	}
}

// StoreBase64 decodes and persists a base64-encoded image/media payload.
func (m *MediaStore) StoreBase64(recordID, filename, mimeType, dataBase64, caption string, meta map[string]string) (*MediaAsset, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(dataBase64))
	if err != nil {
		return nil, fmt.Errorf("decode media base64: %w", err)
	}
	return m.StoreBytes(recordID, filename, mimeType, raw, caption, meta)
}

// StoreBytes persists the original media bytes (content-addressed by SHA-256)
// and generates a WebP preview representation without discarding visual fidelity.
func (m *MediaStore) StoreBytes(recordID, filename, mimeType string, raw []byte, caption string, meta map[string]string) (*MediaAsset, error) {
	if len(raw) == 0 {
		return nil, errors.New("media payload is empty")
	}
	if m.warmDir == "" {
		return nil, errors.New("warm media storage directory is not configured")
	}

	origDir := filepath.Join(m.warmDir, "media", "originals")
	webpDir := filepath.Join(m.warmDir, "media", "webp")
	if err := os.MkdirAll(origDir, 0o750); err != nil {
		return nil, fmt.Errorf("create originals directory: %w", err)
	}
	if err := os.MkdirAll(webpDir, 0o750); err != nil {
		return nil, fmt.Errorf("create webp directory: %w", err)
	}

	sum := sha256.Sum256(raw)
	shaHex := hex.EncodeToString(sum[:])

	mimeType = detectMediaMime(mimeType, filename, raw)
	ext := extForMime(mimeType, filename)
	if strings.TrimSpace(filename) == "" {
		filename = shaHex[:12] + ext
	}

	origPath := filepath.Join(origDir, shaHex+ext)
	if _, err := os.Stat(origPath); errors.Is(err, os.ErrNotExist) {
		if err := atomicWriteFile(origPath, raw, 0o640); err != nil {
			return nil, fmt.Errorf("write original media: %w", err)
		}
	}

	width, height := decodeImageDimensions(raw)

	webpPath := filepath.Join(webpDir, shaHex+".webp")
	webpStatus := "fallback_original"
	var webpBytes int64
	var webpW, webpH int

	if mimeType == "image/webp" {
		if _, err := os.Stat(webpPath); errors.Is(err, os.ErrNotExist) {
			_ = atomicWriteFile(webpPath, raw, 0o640)
		}
		webpStatus = "native_webp"
		webpBytes = int64(len(raw))
		webpW, webpH = width, height
	} else if strings.HasPrefix(mimeType, "image/") {
		if err := m.convertToWebP(origPath, webpPath, width, height); err == nil {
			if st, statErr := os.Stat(webpPath); statErr == nil && st.Size() > 0 {
				webpStatus = "converted"
				webpBytes = st.Size()
				if wb, rErr := os.ReadFile(webpPath); rErr == nil {
					webpW, webpH = decodeImageDimensions(wb)
				}
			}
		}
	}

	if webpStatus == "fallback_original" {
		webpPath = ""
	}

	mediaID, err := newID("med")
	if err != nil {
		return nil, err
	}

	metaCopy := make(map[string]string, len(meta)+2)
	for k, v := range meta {
		metaCopy[k] = v
	}
	if width > 0 && height > 0 {
		metaCopy["dimensions"] = fmt.Sprintf("%dx%d", width, height)
	}
	metaCopy["sha256"] = shaHex

	return &MediaAsset{
		ID:             mediaID,
		RecordID:       recordID,
		Filename:       filepath.Base(filename),
		MimeType:       mimeType,
		OriginalPath:   origPath,
		OriginalBytes:  int64(len(raw)),
		OriginalSHA256: shaHex,
		WebPPath:       webpPath,
		WebPBytes:      webpBytes,
		WebPStatus:     webpStatus,
		Width:          width,
		Height:         height,
		WebPWidth:      webpW,
		WebPHeight:     webpH,
		Caption:        strings.TrimSpace(caption),
		Metadata:       metaCopy,
		Tier:           TierWarm,
		CreatedAt:      time.Now().UTC(),
	}, nil
}

func (m *MediaStore) convertToWebP(srcPath, dstPath string, width, height int) error {
	if st, err := os.Stat(dstPath); err == nil && st.Size() > 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmpDst := dstPath + ".tmp"
	_ = os.Remove(tmpDst)

	if m.cwebpBin != "" {
		args := []string{"-quiet", "-q", strconv.Itoa(m.quality)}
		if m.maxEdge > 0 && (width > m.maxEdge || height > m.maxEdge) {
			if width >= height {
				args = append(args, "-resize", strconv.Itoa(m.maxEdge), "0")
			} else {
				args = append(args, "-resize", "0", strconv.Itoa(m.maxEdge))
			}
		}
		args = append(args, srcPath, "-o", tmpDst)
		cmd := exec.CommandContext(ctx, m.cwebpBin, args...)
		if err := cmd.Run(); err == nil {
			if st, sErr := os.Stat(tmpDst); sErr == nil && st.Size() > 0 {
				return os.Rename(tmpDst, dstPath)
			}
		}
		_ = os.Remove(tmpDst)
	}

	if m.ffmpeg != "" {
		vf := fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease", m.maxEdge, m.maxEdge)
		cmd := exec.CommandContext(ctx, m.ffmpeg,
			"-y", "-loglevel", "error",
			"-i", srcPath,
			"-vf", vf,
			"-c:v", "libwebp",
			"-quality", strconv.Itoa(m.quality),
			tmpDst,
		)
		if err := cmd.Run(); err == nil {
			if st, sErr := os.Stat(tmpDst); sErr == nil && st.Size() > 0 {
				return os.Rename(tmpDst, dstPath)
			}
		}
		_ = os.Remove(tmpDst)
	}
	return errors.New("no webp encoder available (cwebp/ffmpeg)")
}

func detectMediaMime(declared, filename string, raw []byte) string {
	d := strings.ToLower(strings.TrimSpace(declared))
	if d != "" && strings.Contains(d, "/") {
		return d
	}
	if len(raw) >= 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		return "image/webp"
	}
	if len(raw) >= 8 && bytes.Equal(raw[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff {
		return "image/jpeg"
	}
	if len(raw) >= 6 && (string(raw[:6]) == "GIF87a" || string(raw[:6]) == "GIF89a") {
		return "image/gif"
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return "application/octet-stream"
	}
}

func extForMime(mimeType, filename string) string {
	switch strings.ToLower(mimeType) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	}
	if ext := strings.ToLower(filepath.Ext(filename)); ext != "" && len(ext) <= 8 {
		return ext
	}
	return ".bin"
}

// decodeImageDimensions reads width and height for PNG/JPEG/GIF (via stdlib)
// and WebP (VP8/VP8L/VP8X header parsing in pure Go).
func decodeImageDimensions(raw []byte) (int, int) {
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		return cfg.Width, cfg.Height
	}
	return decodeWebPDimensions(raw)
}

func decodeWebPDimensions(raw []byte) (int, int) {
	if len(raw) < 30 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WEBP" {
		return 0, 0
	}
	chunk := string(raw[12:16])
	switch chunk {
	case "VP8X":
		if len(raw) >= 30 {
			w := 1 + int(raw[24]) | (int(raw[25]) << 8) | (int(raw[26]) << 16)
			h := 1 + int(raw[27]) | (int(raw[28]) << 8) | (int(raw[29]) << 16)
			return w, h
		}
	case "VP8L":
		if len(raw) >= 25 && raw[20] == 0x2f {
			bits := binary.LittleEndian.Uint32(raw[21:25])
			w := int(bits&0x3fff) + 1
			h := int((bits>>14)&0x3fff) + 1
			return w, h
		}
	case "VP8 ":
		if len(raw) >= 30 && raw[23] == 0x9d && raw[24] == 0x01 && raw[25] == 0x2a {
			w := int(binary.LittleEndian.Uint16(raw[26:28]) & 0x3fff)
			h := int(binary.LittleEndian.Uint16(raw[28:30]) & 0x3fff)
			return w, h
		}
	}
	return 0, 0
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func newID(prefix string) (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + "-" + hex.EncodeToString(buf), nil
}
