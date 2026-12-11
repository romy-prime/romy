package storage

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// GGUFMetadata holds safe, read-only header fields parsed from a GGUF file.
type GGUFMetadata struct {
	Version       uint32 `json:"gguf_version"`
	TensorCount   uint64 `json:"tensor_count"`
	MetadataCount uint64 `json:"metadata_kv_count"`
	Name          string `json:"name,omitempty"`
	Architecture  string `json:"architecture,omitempty"`
	SizeLabel     string `json:"size_label,omitempty"`
	FileType      string `json:"quantization,omitempty"`
	ContextLength uint64 `json:"context_length,omitempty"`
}

// GGUFModelFile describes one .gguf file found under a Romy-managed model store.
type GGUFModelFile struct {
	Path        string        `json:"path"`
	RelPath     string        `json:"rel_path"`
	Filename    string        `json:"filename"`
	StoreRoot   string        `json:"store_root"`
	SizeBytes   int64         `json:"size_bytes"`
	ModifiedAt  time.Time     `json:"modified_at"`
	ValidHeader bool          `json:"valid_header"`
	Metadata    *GGUFMetadata `json:"metadata,omitempty"`
	SplitIndex  int           `json:"split_index,omitempty"`
	SplitCount  int           `json:"split_count,omitempty"`
	Launchable  bool          `json:"launchable"`
	Error       string        `json:"error,omitempty"`
}

const (
	ggufTypeUint8   uint32 = 0
	ggufTypeInt8    uint32 = 1
	ggufTypeUint16  uint32 = 2
	ggufTypeInt16   uint32 = 3
	ggufTypeUint32  uint32 = 4
	ggufTypeInt32   uint32 = 5
	ggufTypeFloat32 uint32 = 6
	ggufTypeBool    uint32 = 7
	ggufTypeString  uint32 = 8
	ggufTypeArray   uint32 = 9
	ggufTypeUint64  uint32 = 10
	ggufTypeInt64   uint32 = 11
	ggufTypeFloat64 uint32 = 12

	maxGGUFKVCount      = 4096
	maxGGUFArrayLen     = 1_000_000
	maxGGUFKeyLen       = 1024
	maxGGUFStringRetain = 4096
	maxGGUFStringSkip   = 64 * 1024 * 1024
	maxGGUFScanFiles    = 512
	maxGGUFScanDepth    = 6
)

var ggufSplitPattern = regexp.MustCompile(`-(\d{5})-of-(\d{5})\.gguf$`)

// InspectGGUFFile opens path read-only and parses its GGUF v2/v3 header without
// reading tensor weights.
func InspectGGUFFile(path string) (GGUFMetadata, error) {
	f, err := os.Open(path)
	if err != nil {
		return GGUFMetadata{}, err
	}
	defer f.Close()
	return ParseGGUFHeader(f)
}

// ParseGGUFHeader parses GGUF v2/v3 header metadata from r with strict bounds.
func ParseGGUFHeader(r io.Reader) (GGUFMetadata, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	var magic [4]byte
	if _, err := io.ReadFull(br, magic[:]); err != nil {
		return GGUFMetadata{}, fmt.Errorf("read GGUF magic: %w", err)
	}
	if string(magic[:]) != "GGUF" {
		return GGUFMetadata{}, errors.New("file does not start with GGUF magic header")
	}

	var version uint32
	if err := binary.Read(br, binary.LittleEndian, &version); err != nil {
		return GGUFMetadata{}, fmt.Errorf("read GGUF version: %w", err)
	}
	if version < 2 || version > 3 {
		return GGUFMetadata{}, fmt.Errorf("unsupported GGUF version %d", version)
	}

	var tensorCount, kvCount uint64
	if err := binary.Read(br, binary.LittleEndian, &tensorCount); err != nil {
		return GGUFMetadata{}, fmt.Errorf("read GGUF tensor count: %w", err)
	}
	if err := binary.Read(br, binary.LittleEndian, &kvCount); err != nil {
		return GGUFMetadata{}, fmt.Errorf("read GGUF metadata count: %w", err)
	}

	meta := GGUFMetadata{
		Version:       version,
		TensorCount:   tensorCount,
		MetadataCount: kvCount,
	}

	limit := kvCount
	if limit > maxGGUFKVCount {
		limit = maxGGUFKVCount
	}
	contextByKey := map[string]uint64{}

	for i := uint64(0); i < limit; i++ {
		key, err := readGGUFString(br, maxGGUFKeyLen)
		if err != nil {
			return meta, fmt.Errorf("read GGUF metadata key %d: %w", i, err)
		}
		var valType uint32
		if err := binary.Read(br, binary.LittleEndian, &valType); err != nil {
			return meta, fmt.Errorf("read GGUF value type for %q: %w", key, err)
		}

		switch key {
		case "general.name":
			if valType == ggufTypeString {
				v, err := readGGUFString(br, maxGGUFStringRetain)
				if err != nil {
					return meta, err
				}
				meta.Name = strings.TrimSpace(v)
				continue
			}
		case "general.architecture":
			if valType == ggufTypeString {
				v, err := readGGUFString(br, maxGGUFStringRetain)
				if err != nil {
					return meta, err
				}
				meta.Architecture = strings.TrimSpace(v)
				continue
			}
		case "general.size_label":
			if valType == ggufTypeString {
				v, err := readGGUFString(br, maxGGUFStringRetain)
				if err != nil {
					return meta, err
				}
				meta.SizeLabel = strings.TrimSpace(v)
				continue
			}
		case "general.file_type":
			if v, ok, err := readGGUFUintLike(br, valType); err != nil {
				return meta, err
			} else if ok {
				meta.FileType = ggufFileTypeLabel(uint32(v))
				continue
			}
		default:
			if strings.HasSuffix(key, ".context_length") {
				if v, ok, err := readGGUFUintLike(br, valType); err != nil {
					return meta, err
				} else if ok {
					contextByKey[key] = v
					continue
				}
			}
		}

		if err := skipGGUFValue(br, valType, 0); err != nil {
			return meta, fmt.Errorf("skip GGUF value for %q: %w", key, err)
		}
	}

	if meta.Architecture != "" {
		if ctxLen, ok := contextByKey[meta.Architecture+".context_length"]; ok {
			meta.ContextLength = ctxLen
		}
	}
	if meta.ContextLength == 0 {
		for _, v := range contextByKey {
			if v > meta.ContextLength {
				meta.ContextLength = v
			}
		}
	}
	return meta, nil
}

// ScanGGUFDirectory walks root read-only (never following symlinks outside root)
// and inspects all .gguf files found up to bounded depth and count.
func ScanGGUFDirectory(root string) ([]GGUFModelFile, error) {
	canonicalRoot, err := CanonicalPath(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(canonicalRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []GGUFModelFile{}, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("GGUF store path %q is not a directory", canonicalRoot)
	}

	results := make([]GGUFModelFile, 0)
	walkErr := filepath.WalkDir(canonicalRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(canonicalRoot, path)
		if relErr != nil {
			return nil
		}
		if d.IsDir() {
			if rel != "." {
				depth := strings.Count(rel, string(filepath.Separator)) + 1
				if depth > maxGGUFScanDepth {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".gguf") {
			return nil
		}
		if len(results) >= maxGGUFScanFiles {
			return filepath.SkipAll
		}
		fi, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		entry := GGUFModelFile{
			Path:       path,
			RelPath:    filepath.ToSlash(rel),
			Filename:   d.Name(),
			StoreRoot:  canonicalRoot,
			SizeBytes:  fi.Size(),
			ModifiedAt: fi.ModTime().UTC(),
			Launchable: true,
		}
		if matches := ggufSplitPattern.FindStringSubmatch(strings.ToLower(d.Name())); len(matches) == 3 {
			idx, _ := strconv.Atoi(matches[1])
			total, _ := strconv.Atoi(matches[2])
			entry.SplitIndex = idx
			entry.SplitCount = total
			entry.Launchable = idx == 1
		}
		meta, parseErr := InspectGGUFFile(path)
		if parseErr != nil {
			entry.Error = parseErr.Error()
			entry.Launchable = false
		} else {
			entry.ValidHeader = true
			entry.Metadata = &meta
		}
		results = append(results, entry)
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	sort.Slice(results, func(i, j int) bool {
		return results[i].RelPath < results[j].RelPath
	})
	return results, nil
}

func readGGUFString(r *bufio.Reader, maxLen uint64) (string, error) {
	var n uint64
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return "", err
	}
	if n > maxGGUFStringSkip {
		return "", fmt.Errorf("GGUF string length %d exceeds limit", n)
	}
	if n > maxLen {
		if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
			return "", err
		}
		return "", nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}

func readGGUFUintLike(r *bufio.Reader, valType uint32) (uint64, bool, error) {
	switch valType {
	case ggufTypeUint8:
		var v uint8
		err := binary.Read(r, binary.LittleEndian, &v)
		return uint64(v), true, err
	case ggufTypeUint16:
		var v uint16
		err := binary.Read(r, binary.LittleEndian, &v)
		return uint64(v), true, err
	case ggufTypeUint32:
		var v uint32
		err := binary.Read(r, binary.LittleEndian, &v)
		return uint64(v), true, err
	case ggufTypeInt32:
		var v int32
		err := binary.Read(r, binary.LittleEndian, &v)
		if v < 0 {
			return 0, true, err
		}
		return uint64(v), true, err
	case ggufTypeUint64:
		var v uint64
		err := binary.Read(r, binary.LittleEndian, &v)
		return v, true, err
	case ggufTypeInt64:
		var v int64
		err := binary.Read(r, binary.LittleEndian, &v)
		if v < 0 {
			return 0, true, err
		}
		return uint64(v), true, err
	default:
		return 0, false, nil
	}
}

func fixedGGUFTypeSize(valType uint32) (int64, bool) {
	switch valType {
	case ggufTypeUint8, ggufTypeInt8, ggufTypeBool:
		return 1, true
	case ggufTypeUint16, ggufTypeInt16:
		return 2, true
	case ggufTypeUint32, ggufTypeInt32, ggufTypeFloat32:
		return 4, true
	case ggufTypeUint64, ggufTypeInt64, ggufTypeFloat64:
		return 8, true
	default:
		return 0, false
	}
}

func skipGGUFValue(r *bufio.Reader, valType uint32, depth int) error {
	if depth > 4 {
		return errors.New("GGUF array nesting exceeds limit")
	}
	if size, ok := fixedGGUFTypeSize(valType); ok {
		_, err := io.CopyN(io.Discard, r, size)
		return err
	}
	switch valType {
	case ggufTypeString:
		var n uint64
		if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
			return err
		}
		if n > maxGGUFStringSkip {
			return fmt.Errorf("GGUF string length %d exceeds limit", n)
		}
		_, err := io.CopyN(io.Discard, r, int64(n))
		return err
	case ggufTypeArray:
		var elemType uint32
		if err := binary.Read(r, binary.LittleEndian, &elemType); err != nil {
			return err
		}
		var count uint64
		if err := binary.Read(r, binary.LittleEndian, &count); err != nil {
			return err
		}
		if count > maxGGUFArrayLen {
			return fmt.Errorf("GGUF array length %d exceeds limit", count)
		}
		if elemSize, ok := fixedGGUFTypeSize(elemType); ok {
			_, err := io.CopyN(io.Discard, r, int64(count)*elemSize)
			return err
		}
		for i := uint64(0); i < count; i++ {
			if err := skipGGUFValue(r, elemType, depth+1); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown GGUF value type %d", valType)
	}
}

func ggufFileTypeLabel(fileType uint32) string {
	switch fileType {
	case 0:
		return "F32"
	case 1:
		return "F16"
	case 2:
		return "Q4_0"
	case 3:
		return "Q4_1"
	case 7:
		return "Q8_0"
	case 8:
		return "Q5_0"
	case 9:
		return "Q5_1"
	case 10:
		return "Q2_K"
	case 11:
		return "Q3_K_S"
	case 12:
		return "Q3_K_M"
	case 13:
		return "Q3_K_L"
	case 14:
		return "Q4_K_S"
	case 15:
		return "Q4_K_M"
	case 16:
		return "Q5_K_S"
	case 17:
		return "Q5_K_M"
	case 18:
		return "Q6_K"
	case 19:
		return "IQ2_XXS"
	case 20:
		return "IQ2_XS"
	case 21:
		return "Q2_K_S"
	case 22:
		return "IQ3_XS"
	case 23:
		return "IQ3_XXS"
	case 24:
		return "IQ1_S"
	case 25:
		return "IQ4_NL"
	case 26:
		return "IQ3_S"
	case 27:
		return "IQ3_M"
	case 28:
		return "IQ2_S"
	case 29:
		return "IQ2_M"
	case 30:
		return "IQ4_XS"
	case 31:
		return "IQ1_M"
	case 32:
		return "BF16"
	default:
		return fmt.Sprintf("type-%d", fileType)
	}
}
