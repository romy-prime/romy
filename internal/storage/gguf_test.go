package storage

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func buildTestGGUF(t *testing.T, name, arch, sizeLabel string, fileType uint32, ctxLen uint32) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("GGUF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(3))  // version 3
	_ = binary.Write(&buf, binary.LittleEndian, uint64(12)) // tensor count
	_ = binary.Write(&buf, binary.LittleEndian, uint64(6))  // 6 metadata kvs

	writeStr := func(s string) {
		_ = binary.Write(&buf, binary.LittleEndian, uint64(len(s)))
		buf.WriteString(s)
	}
	writeKVStr := func(k, v string) {
		writeStr(k)
		_ = binary.Write(&buf, binary.LittleEndian, ggufTypeString)
		writeStr(v)
	}
	writeKVU32 := func(k string, v uint32) {
		writeStr(k)
		_ = binary.Write(&buf, binary.LittleEndian, ggufTypeUint32)
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}

	writeKVStr("general.architecture", arch)
	writeKVStr("general.name", name)
	writeKVStr("general.size_label", sizeLabel)
	writeKVU32("general.file_type", fileType)
	// Include a string array (like tokenizer.ggml.tokens) to verify skipping works cleanly.
	writeStr("tokenizer.ggml.tokens")
	_ = binary.Write(&buf, binary.LittleEndian, ggufTypeArray)
	_ = binary.Write(&buf, binary.LittleEndian, ggufTypeString)
	_ = binary.Write(&buf, binary.LittleEndian, uint64(2))
	writeStr("hello")
	writeStr("world")

	writeKVU32(arch+".context_length", ctxLen)
	return buf.Bytes()
}

func TestParseGGUFHeaderAndScanDirectory(t *testing.T) {
	dir := t.TempDir()
	validBytes := buildTestGGUF(t, "Qwen2.5 Coder 7B", "qwen2", "7B", 15, 32768)
	singlePath := filepath.Join(dir, "qwen2.5-coder-7b-q4_k_m.gguf")
	if err := os.WriteFile(singlePath, validBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Split shards: shard 1 is launchable, shard 2 is not.
	shardDir := filepath.Join(dir, "big-model")
	if err := os.MkdirAll(shardDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shardDir, "llama-00001-of-00002.gguf"), validBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shardDir, "llama-00002-of-00002.gguf"), validBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Corrupt .gguf file and non-gguf file.
	if err := os.WriteFile(filepath.Join(dir, "broken.gguf"), []byte("NOT_GGUF"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.txt"), []byte("ignore me"), 0o600); err != nil {
		t.Fatal(err)
	}

	files, err := ScanGGUFDirectory(dir)
	if err != nil {
		t.Fatalf("ScanGGUFDirectory: %v", err)
	}
	if len(files) != 4 {
		t.Fatalf("expected 4 .gguf entries, got %d: %+v", len(files), files)
	}

	byRel := make(map[string]GGUFModelFile, len(files))
	for _, f := range files {
		byRel[f.RelPath] = f
	}

	single := byRel["qwen2.5-coder-7b-q4_k_m.gguf"]
	if !single.ValidHeader || !single.Launchable || single.Metadata == nil {
		t.Fatalf("expected valid launchable single GGUF, got %+v", single)
	}
	if single.Metadata.Name != "Qwen2.5 Coder 7B" ||
		single.Metadata.Architecture != "qwen2" ||
		single.Metadata.FileType != "Q4_K_M" ||
		single.Metadata.ContextLength != 32768 ||
		single.Metadata.SizeLabel != "7B" {
		t.Fatalf("unexpected parsed metadata: %+v", single.Metadata)
	}

	shard1 := byRel["big-model/llama-00001-of-00002.gguf"]
	if !shard1.Launchable || shard1.SplitIndex != 1 || shard1.SplitCount != 2 {
		t.Fatalf("unexpected shard1: %+v", shard1)
	}
	shard2 := byRel["big-model/llama-00002-of-00002.gguf"]
	if shard2.Launchable || shard2.SplitIndex != 2 || shard2.SplitCount != 2 {
		t.Fatalf("expected shard2 non-launchable, got %+v", shard2)
	}

	broken := byRel["broken.gguf"]
	if broken.ValidHeader || broken.Launchable || broken.Error == "" {
		t.Fatalf("expected broken GGUF error, got %+v", broken)
	}
}
