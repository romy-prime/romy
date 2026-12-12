package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"romy/internal/intake"
	"romy/internal/jobs"
	"romy/internal/memory"
)

// VividAssetMeta stores non-secret metadata for one preserved vivid file
// (original STL, PDF, or image + optional fast WebP/PNG preview).
type VividAssetMeta struct {
	ID            string    `json:"id"`
	Filename      string    `json:"filename"`
	MIMEType      string    `json:"mime_type"`
	PreviewMIME   string    `json:"preview_mime,omitempty"`
	HasOriginal   bool      `json:"has_original"`
	HasPreview    bool      `json:"has_preview"`
	DocumentID    string    `json:"document_id,omitempty"`
	Collection    string    `json:"collection,omitempty"`
	Category      string    `json:"category"`
	StorageMode   string    `json:"storage_mode"`
	OriginalBytes int64     `json:"original_bytes"`
	PreviewBytes  int64     `json:"preview_bytes,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// IntakeUploadFile represents one raw uploaded file passed to KnowledgeIntakeUpload.
type IntakeUploadFile struct {
	Filename string
	Data     []byte
}

// IntakeFileReport describes the outcome of processing one uploaded file.
type IntakeFileReport struct {
	Filename      string   `json:"filename"`
	DocumentID    string   `json:"document_id,omitempty"`
	Title         string   `json:"title"`
	Collection    string   `json:"collection"`
	Category      string   `json:"category"`
	StorageMode   string   `json:"storage_mode"` // vivid, reduced
	Extractor     string   `json:"extractor"`
	OriginalBytes int64    `json:"original_bytes"`
	ReducedBytes  int64    `json:"reduced_bytes"`
	Changed       bool     `json:"changed"`
	AssetID       string   `json:"asset_id,omitempty"`
	AssetURL      string   `json:"asset_url,omitempty"`
	PreviewURL    string   `json:"preview_url,omitempty"`
	VisualCount      int      `json:"visual_count"`
	VisionJobID      string   `json:"vision_job_id,omitempty"`
	VisionModel      string   `json:"vision_model,omitempty"`
	DetectedLanguage string   `json:"detected_language,omitempty"`
	TranslateJobID   string   `json:"translate_job_id,omitempty"`
	TranslateModel   string   `json:"translate_model,omitempty"`
	Notes            []string `json:"notes,omitempty"`
	Error         string   `json:"error,omitempty"`
}

func (s *Service) knowledgeAssetsDir() string {
	if s == nil || strings.TrimSpace(s.stateDir) == "" {
		return ""
	}
	return filepath.Join(s.stateDir, "knowledge-assets")
}

// IntakeCapabilities reports available document/e-book/PDF/3D converters AND
// the best locally installed Ollama vision model for Romy's Vision 2nd Pass.
func (s *Service) IntakeCapabilities(ctx context.Context) intake.ToolCapabilities {
	caps := intake.DetectCapabilities()
	if backendID, _, model, ok := s.findVisionModel(ctx); ok {
		caps.VisionAvailable = true
		caps.VisionModel = model
		caps.VisionBackendID = backendID
	}
	return caps
}

func (s *Service) findVisionModel(ctx context.Context) (backendID, endpoint, model string, ok bool) {
	if s == nil {
		return "", "", "", false
	}
	cat := s.ModelCatalogue(ctx)
	backendsByID := map[string]struct {
		endpoint string
		target   string
		enabled  bool
	}{}
	for _, b := range s.Backends() {
		if b.Provider == "ollama" && b.Enabled && s.IsManagedBackend(b.ID) {
			backendsByID[b.ID] = struct {
				endpoint string
				target   string
				enabled  bool
			}{endpoint: strings.TrimRight(b.BaseURL, "/"), target: strings.ToLower(b.ExecutionTarget), enabled: true}
		}
	}

	bestScore := -1
	for _, entry := range cat.Entries {
		for _, art := range entry.Artifacts {
			for _, inst := range art.Installations {
				if inst.Provider != "ollama" {
					continue
				}
				bInfo, found := backendsByID[inst.BackendID]
				if !found || !bInfo.enabled || bInfo.endpoint == "" {
					continue
				}
				score := visionModelScore(inst.ModelID, inst.BackendID, bInfo.target)
				if score > bestScore {
					bestScore = score
					backendID = inst.BackendID
					endpoint = bInfo.endpoint
					model = inst.ModelID
					ok = true
				}
			}
		}
	}
	return backendID, endpoint, model, ok
}

func visionModelScore(modelID, backendID, execTarget string) int {
	low := strings.ToLower(strings.TrimSpace(modelID))
	score := -1
	switch {
	case strings.Contains(low, "granite3.2-vision"):
		score = 100
	case strings.Contains(low, "qwen2.5vl") || strings.Contains(low, "qwen2-vl") || strings.Contains(low, "llama3.2-vision"):
		score = 95
	case strings.Contains(low, "minicpm-v") || strings.Contains(low, "llava") || strings.Contains(low, "bakllava") || strings.Contains(low, "pixtral") || strings.Contains(low, "moondream"):
		score = 85
	case strings.Contains(low, "vision") || strings.Contains(low, "-vl"):
		score = 80
	case strings.HasPrefix(low, "gemma3:") && !strings.Contains(low, ":1b"):
		score = 70
	default:
		return -1
	}
	t := strings.ToLower(execTarget + " " + backendID)
	switch {
	case strings.Contains(t, "cuda") || strings.Contains(t, "nvidia") || strings.Contains(t, "ollama-local"):
		score += 25
	case strings.Contains(t, "rocm") || strings.Contains(t, "discrete"):
		score += 20
	case strings.Contains(t, "igpu") || strings.Contains(t, "vulkan"):
		score += 8
	case strings.Contains(t, "gpu"):
		score += 12
	}
	return score
}

func newAssetID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "kasset-" + hex.EncodeToString(b[:])
}

func (s *Service) saveVividAsset(ctx context.Context, processed intake.ProcessedFile, rawOriginal []byte, docID, collection string) (VividAssetMeta, error) {
	dir := s.knowledgeAssetsDir()
	if dir == "" {
		return VividAssetMeta{}, errors.New("asset directory unavailable")
	}
	id := newAssetID()
	assetDir := filepath.Join(dir, id)
	if err := os.MkdirAll(assetDir, 0o700); err != nil {
		return VividAssetMeta{}, err
	}

	meta := VividAssetMeta{
		ID:            id,
		Filename:      processed.Filename,
		MIMEType:      guessAssetMIME(processed.Ext),
		DocumentID:    docID,
		Collection:    collection,
		Category:      processed.Category,
		StorageMode:   processed.StorageMode,
		OriginalBytes: int64(len(rawOriginal)),
		CreatedAt:     time.Now().UTC(),
	}

	if processed.KeepOriginal && len(rawOriginal) > 0 {
		if err := os.WriteFile(filepath.Join(assetDir, "original"), rawOriginal, 0o600); err != nil {
			return VividAssetMeta{}, err
		}
		meta.HasOriginal = true
	}

	if len(processed.Visuals) > 0 && len(processed.Visuals[0].Data) > 0 {
		previewBytes, previewMIME := intake.ConvertToWebP(ctx, processed.Visuals[0].Data, processed.Visuals[0].MIMEType)
		if err := os.WriteFile(filepath.Join(assetDir, "preview"), previewBytes, 0o600); err == nil {
			meta.HasPreview = true
			meta.PreviewMIME = previewMIME
			meta.PreviewBytes = int64(len(previewBytes))
		}
	}

	rawMeta, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(assetDir, "meta.json"), rawMeta, 0o600); err != nil {
		return VividAssetMeta{}, err
	}
	return meta, nil
}

// OpenKnowledgeAsset locates a stored vivid asset (original or WebP/PNG preview).
func (s *Service) OpenKnowledgeAsset(assetID, variant string) (meta VividAssetMeta, filePath, contentType string, err error) {
	assetID = strings.TrimSpace(assetID)
	if !strings.HasPrefix(assetID, "kasset-") || strings.ContainsAny(assetID, `/\..`) {
		return meta, "", "", errors.New("invalid asset id")
	}
	dir := s.knowledgeAssetsDir()
	if dir == "" {
		return meta, "", "", errors.New("asset directory unavailable")
	}
	assetDir := filepath.Join(dir, assetID)
	rawMeta, err := os.ReadFile(filepath.Join(assetDir, "meta.json"))
	if err != nil {
		return meta, "", "", errors.New("knowledge asset not found")
	}
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return meta, "", "", errors.New("corrupt knowledge asset metadata")
	}
	if strings.EqualFold(strings.TrimSpace(variant), "preview") && meta.HasPreview {
		ct := meta.PreviewMIME
		if ct == "" {
			ct = "image/webp"
		}
		return meta, filepath.Join(assetDir, "preview"), ct, nil
	}
	if meta.HasOriginal {
		ct := meta.MIMEType
		if ct == "" {
			ct = "application/octet-stream"
		}
		return meta, filepath.Join(assetDir, "original"), ct, nil
	}
	if meta.HasPreview {
		return meta, filepath.Join(assetDir, "preview"), meta.PreviewMIME, nil
	}
	return meta, "", "", errors.New("knowledge asset file missing")
}

// KnowledgeAssetItem enriches a preserved VividAssetMeta with serving URLs and
// linked Knowledge Document metadata for the Romy-Face Visual/Media Gallery.
type KnowledgeAssetItem struct {
	VividAssetMeta
	AssetURL       string `json:"asset_url"`
	PreviewURL     string `json:"preview_url,omitempty"`
	DocumentTitle  string `json:"document_title,omitempty"`
	CurrentVersion int    `json:"current_version,omitempty"`
}

func normalizeAssetCategoryFilter(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "", "all":
		return ""
	case "image", "images", "img", "photo", "photos":
		return "image"
	case "pdf", "pdfs":
		return "pdf"
	case "cad", "stl", "3d", "mesh":
		return "cad"
	case "document", "documents", "doc", "docs", "ebook", "text":
		return "document"
	default:
		return strings.ToLower(strings.TrimSpace(cat))
	}
}

func assetMatchesCategory(meta VividAssetMeta, filter string) bool {
	if filter == "" {
		return true
	}
	cat := strings.ToLower(strings.TrimSpace(meta.Category))
	mime := strings.ToLower(strings.TrimSpace(meta.MIMEType))
	ext := strings.ToLower(filepath.Ext(meta.Filename))
	switch filter {
	case "image":
		return cat == "image" || strings.HasPrefix(mime, "image/")
	case "pdf":
		return cat == "pdf" || mime == "application/pdf" || ext == ".pdf"
	case "cad":
		return cat == "cad" || cat == "3d" || mime == "model/stl" || ext == ".stl"
	case "document":
		return !strings.HasPrefix(mime, "image/") && mime != "application/pdf" && ext != ".pdf" && mime != "model/stl" && ext != ".stl"
	default:
		return cat == filter
	}
}

func extractAssetIDFromRef(ref string) string {
	if !strings.HasPrefix(ref, "/api/v1/knowledge/assets/") {
		return ""
	}
	rest := strings.TrimPrefix(ref, "/api/v1/knowledge/assets/")
	if idx := strings.IndexAny(rest, "?#/"); idx >= 0 {
		rest = rest[:idx]
	}
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "kasset-") && !strings.ContainsAny(rest, `/\..`) {
		return rest
	}
	return ""
}

func (s *Service) buildKnowledgeAssetItem(meta VividAssetMeta, docByID, docByAssetID map[string]memory.KnowledgeDocument) KnowledgeAssetItem {
	item := KnowledgeAssetItem{
		VividAssetMeta: meta,
		AssetURL:       "/api/v1/knowledge/assets/" + meta.ID,
	}
	if meta.HasPreview {
		item.PreviewURL = "/api/v1/knowledge/assets/" + meta.ID + "?variant=preview"
	} else if strings.HasPrefix(strings.ToLower(meta.MIMEType), "image/") && meta.HasOriginal {
		item.PreviewURL = item.AssetURL
	}
	doc, ok := docByID[meta.DocumentID]
	if !ok && docByAssetID != nil {
		doc, ok = docByAssetID[meta.ID]
	}
	if ok {
		if item.DocumentID == "" {
			item.DocumentID = doc.ID
		}
		item.DocumentTitle = doc.Title
		item.CurrentVersion = doc.CurrentVersion
		if item.Collection == "" {
			item.Collection = doc.Collection
		}
	}
	return item
}

// ListKnowledgeAssets returns preserved vivid media/document assets (newest first),
// optionally filtered by collection and normalized media category.
func (s *Service) ListKnowledgeAssets(collection, category string) ([]KnowledgeAssetItem, error) {
	dir := s.knowledgeAssetsDir()
	if dir == "" {
		return []KnowledgeAssetItem{}, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []KnowledgeAssetItem{}, nil
		}
		return nil, err
	}

	colFilter := strings.ToLower(strings.TrimSpace(collection))
	catFilter := normalizeAssetCategoryFilter(category)

	docByID := map[string]memory.KnowledgeDocument{}
	docByAssetID := map[string]memory.KnowledgeDocument{}
	if docs, dErr := s.KnowledgeListDocuments("", 500); dErr == nil {
		for _, d := range docs {
			docByID[d.ID] = d
			if aid := extractAssetIDFromRef(d.SourceRef); aid != "" {
				docByAssetID[aid] = d
			}
		}
	}

	out := make([]KnowledgeAssetItem, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "kasset-") {
			continue
		}
		rawMeta, rErr := os.ReadFile(filepath.Join(dir, entry.Name(), "meta.json"))
		if rErr != nil {
			continue
		}
		var meta VividAssetMeta
		if err := json.Unmarshal(rawMeta, &meta); err != nil || meta.ID == "" {
			continue
		}
		item := s.buildKnowledgeAssetItem(meta, docByID, docByAssetID)
		if colFilter != "" && strings.ToLower(strings.TrimSpace(item.Collection)) != colFilter {
			continue
		}
		if !assetMatchesCategory(item.VividAssetMeta, catFilter) {
			continue
		}
		out = append(out, item)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

// FindKnowledgeAssetForDocument locates the preserved vivid asset associated with
// a KnowledgeDocument (via source_ref asset URL or meta.document_id match).
func (s *Service) FindKnowledgeAssetForDocument(doc memory.KnowledgeDocument) *KnowledgeAssetItem {
	dir := s.knowledgeAssetsDir()
	if dir == "" {
		return nil
	}
	docMap := map[string]memory.KnowledgeDocument{doc.ID: doc}
	if assetID := extractAssetIDFromRef(doc.SourceRef); assetID != "" {
		if rawMeta, err := os.ReadFile(filepath.Join(dir, assetID, "meta.json")); err == nil {
			var meta VividAssetMeta
			if json.Unmarshal(rawMeta, &meta) == nil && meta.ID != "" {
				item := s.buildKnowledgeAssetItem(meta, docMap, map[string]memory.KnowledgeDocument{assetID: doc})
				return &item
			}
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "kasset-") {
			continue
		}
		rawMeta, rErr := os.ReadFile(filepath.Join(dir, entry.Name(), "meta.json"))
		if rErr != nil {
			continue
		}
		var meta VividAssetMeta
		if json.Unmarshal(rawMeta, &meta) == nil && meta.DocumentID == doc.ID {
			item := s.buildKnowledgeAssetItem(meta, docMap, nil)
			return &item
		}
	}
	return nil
}

func guessAssetMIME(ext string) string {
	switch strings.ToLower(ext) {
	case ".pdf":
		return "application/pdf"
	case ".stl":
		return "model/stl"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	case ".epub":
		return "application/epub+zip"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".md", ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

// KnowledgeIntakeUpload processes 1..20 dropped files of any supported format
// (Markdown, HTML, PDF, EPUB, MOBI, DOCX, DOC, ODT, RTF, images, STL 3D meshes),
// applies the vivid-vs-reduced storage policy, indexes Pass 1 immediately into
// romy-know, and kicks off an async Vision Model 2nd Pass when visual frames
// are present and a local vision model is installed.
func (s *Service) KnowledgeIntakeUpload(ctx context.Context, collection, storagePolicy string, visionPass bool, files []IntakeUploadFile) ([]IntakeFileReport, error) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return nil, errors.New("knowledge subsystem is not initialized")
	}
	if len(files) == 0 {
		return nil, errors.New("no files uploaded")
	}
	col := strings.TrimSpace(collection)
	if col == "" {
		col = "general"
	}
	if createdCol, err := eng.Know().UpsertCollection(memory.KnowledgeCollectionInput{
		Name:        col,
		DisplayName: col,
	}); err == nil && createdCol.Name != "" {
		col = createdCol.Name
	}

	visionBackendID, visionEndpoint, visionModel, hasVision := "", "", "", false
	if visionPass {
		visionBackendID, visionEndpoint, visionModel, hasVision = s.findVisionModel(ctx)
	}
	transBackendID, transEndpoint, transModel, hasTranslator := s.findMultilingualModel(ctx)

	type expandedUpload struct {
		Filename   string
		TitleHint  string
		BundleName string
		Data       []byte
	}
	expanded := make([]expandedUpload, 0, len(files))
	reports := make([]IntakeFileReport, 0, len(files))

	for _, f := range files {
		if intake.IsArchiveFilename(f.Filename) {
			bundleName := intake.ArchiveBaseName(f.Filename)
			members, skipped, err := intake.ExtractArchive(ctx, f.Filename, f.Data)
			if err != nil {
				reports = append(reports, IntakeFileReport{
					Filename:      f.Filename,
					Collection:    col,
					OriginalBytes: int64(len(f.Data)),
					Category:      "archive",
					Error:         err.Error(),
				})
				continue
			}
			if len(members) == 0 {
				reports = append(reports, IntakeFileReport{
					Filename:      f.Filename,
					Collection:    col,
					OriginalBytes: int64(len(f.Data)),
					Category:      "archive",
					Error:         fmt.Sprintf("archive contained no supported files (%d unsupported/binary item(s) skipped)", skipped),
				})
				continue
			}
			for _, m := range members {
				titleHint := m.RelPath
				if bundleName != "" && !strings.HasPrefix(strings.ToLower(titleHint), strings.ToLower(bundleName)+"/") {
					titleHint = bundleName + "/" + titleHint
				}
				expanded = append(expanded, expandedUpload{
					Filename:   filepath.Base(m.RelPath),
					TitleHint:  titleHint,
					BundleName: bundleName,
					Data:       m.Data,
				})
			}
			continue
		}
		expanded = append(expanded, expandedUpload{
			Filename: f.Filename,
			Data:     f.Data,
		})
	}

	for _, f := range expanded {
		displayName := f.Filename
		if f.TitleHint != "" {
			displayName = f.TitleHint
		}
		rep := IntakeFileReport{
			Filename:      displayName,
			Collection:    col,
			OriginalBytes: int64(len(f.Data)),
		}
		processed, err := intake.Process(ctx, f.Filename, f.Data, storagePolicy, visionPass)
		if err != nil {
			rep.Error = err.Error()
			reports = append(reports, rep)
			continue
		}
		if f.TitleHint != "" {
			processed.Title = strings.TrimSuffix(f.TitleHint, filepath.Ext(f.TitleHint))
			if processed.Title == "" {
				processed.Title = f.TitleHint
			}
		}

		rep.Title = processed.Title
		rep.Category = processed.Category
		rep.StorageMode = processed.StorageMode
		rep.Extractor = processed.Extractor
		rep.ReducedBytes = processed.ReducedBytes
		rep.VisualCount = len(processed.Visuals)
		rep.Notes = append(rep.Notes, processed.Notes...)
		if f.BundleName != "" {
			rep.Notes = append(rep.Notes, "Unpacked from bundle: "+f.BundleName)
		}

		// Save vivid original and/or fast preview thumbnail when applicable.
		var assetMeta VividAssetMeta
		if processed.KeepOriginal || len(processed.Visuals) > 0 {
			if saved, aErr := s.saveVividAsset(ctx, processed, f.Data, "", col); aErr == nil {
				assetMeta = saved
				rep.AssetID = saved.ID
				if saved.HasOriginal {
					rep.AssetURL = "/api/v1/knowledge/assets/" + saved.ID
				}
				if saved.HasPreview {
					rep.PreviewURL = "/api/v1/knowledge/assets/" + saved.ID + "?variant=preview"
				}
			}
		}

		sourceType := processed.StorageMode + ":" + processed.Category
		sourceRef := displayName
		if rep.AssetURL != "" {
			sourceRef = rep.AssetURL
		} else if rep.PreviewURL != "" {
			sourceRef = rep.PreviewURL
		}

		tags := []string{processed.Category, processed.StorageMode, strings.TrimPrefix(processed.Ext, ".")}
		if f.BundleName != "" {
			tags = append(tags, "bundle:"+f.BundleName)
		}
		doc, changed, iErr := eng.Know().Ingest(memory.KnowledgeIngestInput{
			Collection: col,
			Title:      processed.Title,
			Content:    processed.Markdown,
			SourceType: sourceType,
			SourceRef:  sourceRef,
			Tags:       tags,
			ChangeNote: fmt.Sprintf("Intake via %s (%s mode)", processed.Extractor, processed.StorageMode),
			Provenance: "intake:" + processed.Extractor,
		})
		if iErr != nil {
			rep.Error = iErr.Error()
			reports = append(reports, rep)
			continue
		}
		rep.DocumentID = doc.ID
		rep.Changed = changed

		// Trigger async Vision Model 2nd Pass if visual frames exist & vision model is ready.
		if visionPass && len(processed.Visuals) > 0 {
			if hasVision && s.Jobs != nil {
				job, jErr := s.startVisionEnrichmentJob(doc.ID, col, processed, visionBackendID, visionEndpoint, visionModel)
				if jErr == nil {
					rep.VisionJobID = job.ID
					rep.VisionModel = visionModel
					rep.Notes = append(rep.Notes, fmt.Sprintf("Vision 2nd pass queued on %s (%d visual frame(s)).", visionModel, len(processed.Visuals)))
				}
			} else {
				rep.Notes = append(rep.Notes, "No local vision model detected for 2nd-pass visual captioning (install granite3.2-vision or llava in Romy Manager).")
			}
		}

		// Trigger async English Translation 2nd Pass when non-English text is detected.
		if lang, nonEng := intake.DetectNonEnglishLanguage(processed.Markdown); nonEng {
			rep.DetectedLanguage = lang
			if hasTranslator && s.Jobs != nil && !strings.Contains(processed.Markdown, "## English Translation") {
				if tJob, tErr := s.startTranslationEnrichmentJob(doc.ID, col, processed.Title, lang, processed.Markdown, transBackendID, transEndpoint, transModel); tErr == nil {
					rep.TranslateJobID = tJob.ID
					rep.TranslateModel = transModel
					rep.Notes = append(rep.Notes, fmt.Sprintf("Detected %s document — queued automatic English translation on %s.", lang, transModel))
				}
			}
		}

		_ = assetMeta
		reports = append(reports, rep)
	}
	return reports, nil
}

func (s *Service) startVisionEnrichmentJob(docID, collection string, processed intake.ProcessedFile, backendID, endpoint, model string) (jobs.Job, error) {
	job, err := s.Jobs.Create(jobs.Job{
		Type:      "knowledge.vision",
		Name:      fmt.Sprintf("Vision 2nd Pass: %s", processed.Title),
		BackendID: backendID,
		Model:     model,
		Status:    "queued",
		Message:   fmt.Sprintf("Queued %d visual frame(s) for %s", len(processed.Visuals), model),
	})
	if err != nil {
		return jobs.Job{}, err
	}

	frames := append([]intake.VisualFrame(nil), processed.Visuals...)
	baseMarkdown := processed.Markdown
	category := processed.Category

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		s.pullsMu.Lock()
		s.pullCancels[job.ID] = cancel
		s.pullsMu.Unlock()
		defer func() {
			cancel()
			s.pullsMu.Lock()
			delete(s.pullCancels, job.ID)
			s.pullsMu.Unlock()
		}()

		// Serialize Vision 2nd-Pass jobs one at a time so multiple dropped PDFs
		// never pile onto the same GPU pipe and time out waiting in Ollama's queue.
		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Message = fmt.Sprintf("Waiting for GPU vision slot on %s (%s)…", backendID, model)
		})
		s.visionMu.Lock()
		defer s.visionMu.Unlock()
		if ctx.Err() != nil {
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Status = "cancelled"
				j.Message = "Vision pass cancelled before start"
				j.FinishedAt = time.Now().UTC()
			})
			return
		}

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "running"
			j.StartedAt = time.Now().UTC()
		})

		prompt := visionPromptForCategory(category)
		var section strings.Builder
		section.WriteString(fmt.Sprintf("\n\n## Visual Context (Vision 2nd Pass — %s)\n", model))
		described := 0
		var errs []string

		for idx, fr := range frames {
			if ctx.Err() != nil {
				break
			}
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Progress = float64(idx) / float64(len(frames)) * 100.0
				j.Message = fmt.Sprintf("Analyzing %s (%d/%d) with %s…", fr.Label, idx+1, len(frames), model)
			})
			caption, vErr := callOllamaVision(ctx, endpoint, model, prompt, fr.Data)
			if vErr != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", fr.Label, vErr))
				continue
			}
			described++
			section.WriteString(fmt.Sprintf("\n### %s\n%s\n", fr.Label, strings.TrimSpace(caption)))
		}

		if described > 0 {
			if eng := s.memoryEngine(); eng != nil && eng.Know() != nil {
				enriched := baseMarkdown + section.String()
				_, _ = eng.Know().UpdateDocument(docID, memory.KnowledgeDocumentUpdateInput{
					Content:    &enriched,
					ChangeNote: fmt.Sprintf("Vision 2nd pass (%s: %d visual frame(s))", model, described),
				})
			}
		}

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			if ctx.Err() != nil {
				j.Status = "cancelled"
				j.Message = fmt.Sprintf("Vision pass cancelled (%d/%d frames enriched)", described, len(frames))
			} else if described == 0 && len(errs) > 0 {
				j.Status = "failed"
				j.Error = strings.Join(errs, "; ")
				j.Message = "Vision 2nd pass failed"
			} else {
				j.Status = "succeeded"
				j.Progress = 100
				j.Message = fmt.Sprintf("Enriched %d/%d visual frame(s) in %s via %s", described, len(frames), collection, model)
			}
			j.FinishedAt = time.Now().UTC()
		})
	}()

	return job, nil
}

func visionPromptForCategory(category string) string {
	switch category {
	case "mesh3d":
		return "You are analyzing a 3D isometric CAD render of an STL mesh for a personal engineering knowledge base. Concisely describe its overall 3D geometry, visible mounting holes, flanges, brackets, ribs, symmetry, and likely mechanical purpose. Be factual and do not invent measurements."
	case "pdf":
		return "You are analyzing an extracted figure or page from a technical PDF for a personal knowledge base. Concisely describe diagrams, schematics, tables, charts, or visual layouts, and transcribe any key labels, commands, or technical captions visible."
	default:
		return "You are indexing a visual reference image for a personal knowledge base. Provide a concise, factual description of what is shown, including any visible text, labels, components, diagrams, or notable visual details."
	}
}

func prepareVisionImageBytes(ctx context.Context, raw []byte) []byte {
	// Large extracted PDF schematics (e.g. 4000x3000 PNGs) slow down local
	// multimodal encoders dramatically. Downscale cleanly to <= 1280px JPEG if
	// ImageMagick is installed; otherwise keep original bytes untouched.
	if len(raw) < 200*1024 {
		return raw
	}
	bin, err := exec.LookPath("convert")
	if err != nil {
		bin, err = exec.LookPath("magick")
		if err != nil {
			return raw
		}
	}
	dir, err := os.MkdirTemp("", "romy-vis-*")
	if err != nil {
		return raw
	}
	defer os.RemoveAll(dir)
	inPath := filepath.Join(dir, "in.img")
	outPath := filepath.Join(dir, "out.jpg")
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return raw
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := exec.CommandContext(cctx, bin, inPath, "-resize", "1280x1280>", "-background", "white", "-alpha", "remove", "-quality", "88", outPath).Run(); err != nil {
		return raw
	}
	if scaled, err := os.ReadFile(outPath); err == nil && len(scaled) > 0 && len(scaled) < len(raw) {
		return scaled
	}
	return raw
}

func callOllamaVision(ctx context.Context, endpoint, model, prompt string, imgBytes []byte) (string, error) {
	imgBytes = prepareVisionImageBytes(ctx, imgBytes)
	reqPayload := map[string]any{
		"model":  model,
		"stream": false,
		"messages": []map[string]any{
			{
				"role":    "user",
				"content": prompt,
				"images":  []string{base64.StdEncoding.EncodeToString(imgBytes)},
			},
		},
		"options": map[string]any{
			"temperature": 0.1,
			"num_predict": 320,
		},
	}
	raw, err := json.Marshal(reqPayload)
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(cctx, http.MethodPost, strings.TrimRight(endpoint, "/")+"/api/chat", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 185 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ollama vision HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var parsed struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	text := strings.TrimSpace(parsed.Message.Content)
	if text == "" {
		return "", errors.New("vision model returned empty description")
	}
	return text, nil
}

// TranslateKnowledgeDocument queues an on-demand English translation 2nd pass
// for any existing Knowledge Base document (preserving the original in v1 and
// appending the English translation as an immutable new version).
func (s *Service) TranslateKnowledgeDocument(ctx context.Context, docID string) (jobs.Job, string, error) {
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return jobs.Job{}, "", errors.New("knowledge subsystem is not initialized")
	}
	if s.Jobs == nil {
		return jobs.Job{}, "", errors.New("job manager is not initialized")
	}
	doc, found, err := eng.Know().GetDocument(docID)
	if err != nil {
		return jobs.Job{}, "", err
	}
	if !found || len(doc.Versions) == 0 {
		return jobs.Job{}, "", fmt.Errorf("knowledge document %q not found", docID)
	}
	latest := doc.Versions[len(doc.Versions)-1].Content
	lang, _ := intake.DetectNonEnglishLanguage(latest)
	if lang == "English" {
		lang = "foreign text"
	}
	backendID, endpoint, model, ok := s.findMultilingualModel(ctx)
	if !ok {
		return jobs.Job{}, "", errors.New("no managed local multilingual Ollama model available for translation")
	}
	job, err := s.startTranslationEnrichmentJob(doc.ID, doc.Collection, doc.Title, lang, latest, backendID, endpoint, model)
	return job, lang, err
}

func (s *Service) findMultilingualModel(ctx context.Context) (backendID, endpoint, model string, ok bool) {
	if s == nil {
		return "", "", "", false
	}
	cat := s.ModelCatalogue(ctx)
	backendsByID := map[string]struct {
		endpoint string
		target   string
		enabled  bool
	}{}
	for _, b := range s.Backends() {
		if b.Provider == "ollama" && b.Enabled && s.IsManagedBackend(b.ID) {
			backendsByID[b.ID] = struct {
				endpoint string
				target   string
				enabled  bool
			}{endpoint: strings.TrimRight(b.BaseURL, "/"), target: strings.ToLower(b.ExecutionTarget), enabled: true}
		}
	}

	bestScore := -1
	for _, entry := range cat.Entries {
		for _, art := range entry.Artifacts {
			for _, inst := range art.Installations {
				if inst.Provider != "ollama" {
					continue
				}
				bInfo, found := backendsByID[inst.BackendID]
				if !found || !bInfo.enabled || bInfo.endpoint == "" {
					continue
				}
				if looksLikeEmbeddingOnlyModel(inst.ModelID) || looksLikeVisionOnlyModel(inst.ModelID) || looksLikeGrammarOnlyModel(inst.ModelID) {
					continue
				}
				score := multilingualModelScore(inst.ModelID, inst.BackendID, bInfo.target)
				if score > bestScore {
					bestScore = score
					backendID = inst.BackendID
					endpoint = bInfo.endpoint
					model = inst.ModelID
					ok = true
				}
			}
		}
	}
	return backendID, endpoint, model, ok
}

func multilingualModelScore(modelID, backendID, execTarget string) int {
	low := strings.ToLower(strings.TrimSpace(modelID))
	score := 40
	switch {
	case strings.Contains(low, "qwen2.5:7b") || strings.Contains(low, "qwen3:8b"):
		score = 100
	case strings.Contains(low, "gemma4"):
		score = 96
	case strings.Contains(low, "llama3.1:8b"):
		score = 92
	case strings.Contains(low, "qwen2.5:3b"):
		score = 88
	case strings.Contains(low, "qwen2.5:14b"):
		score = 80
	case strings.Contains(low, "qwen2.5:32b") || strings.Contains(low, "mixtral"):
		score = 55 // too slow for background translation on 8 GiB VRAM
	case looksLikeCodeModel(low):
		return -1
	}
	t := strings.ToLower(execTarget + " " + backendID)
	switch {
	case strings.Contains(t, "cuda") || strings.Contains(t, "nvidia") || strings.Contains(t, "ollama-local"):
		score += 25
	case strings.Contains(t, "rocm") || strings.Contains(t, "discrete"):
		score += 18
	case strings.Contains(t, "igpu") || strings.Contains(t, "vulkan"):
		score += 8
	}
	return score
}

func (s *Service) startTranslationEnrichmentJob(docID, collection, title, sourceLang, baseMarkdown, backendID, endpoint, model string) (jobs.Job, error) {
	chunks := intake.SplitMarkdownForTranslation(baseMarkdown, 2600, 15000)
	if len(chunks) == 0 {
		return jobs.Job{}, errors.New("document has no translatable text")
	}
	job, err := s.Jobs.Create(jobs.Job{
		Type:      "knowledge.translate",
		Name:      fmt.Sprintf("Translate (%s → EN): %s", sourceLang, title),
		BackendID: backendID,
		Model:     model,
		Status:    "queued",
		Message:   fmt.Sprintf("Queued %d section(s) for English translation on %s", len(chunks), model),
	})
	if err != nil {
		return jobs.Job{}, err
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		s.pullsMu.Lock()
		s.pullCancels[job.ID] = cancel
		s.pullsMu.Unlock()
		defer func() {
			cancel()
			s.pullsMu.Lock()
			delete(s.pullCancels, job.ID)
			s.pullsMu.Unlock()
		}()

		s.visionMu.Lock()
		defer s.visionMu.Unlock()
		if ctx.Err() != nil {
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Status = "cancelled"
				j.FinishedAt = time.Now().UTC()
			})
			return
		}
		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "running"
			j.StartedAt = time.Now().UTC()
		})

		var translated strings.Builder
		translated.WriteString(fmt.Sprintf("\n\n## English Translation (Auto-Translated from %s — %s)\n\n", sourceLang, model))
		doneCount := 0
		var errs []string
		for idx, ch := range chunks {
			if ctx.Err() != nil {
				break
			}
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Progress = float64(idx) / float64(len(chunks)) * 100.0
				j.Message = fmt.Sprintf("Translating section %d/%d (%s → English) via %s…", idx+1, len(chunks), sourceLang, model)
			})
			out, tErr := callOllamaTranslate(ctx, endpoint, model, sourceLang, ch)
			if tErr != nil {
				errs = append(errs, fmt.Sprintf("section %d: %v", idx+1, tErr))
				continue
			}
			doneCount++
			if doneCount > 1 {
				translated.WriteString("\n\n")
			}
			translated.WriteString(strings.TrimSpace(out))
		}

		if doneCount > 0 {
			if eng := s.memoryEngine(); eng != nil && eng.Know() != nil {
				// Re-read latest version so we don't clobber a concurrent Vision 2nd pass!
				currentContent := baseMarkdown
				if curDoc, found, gErr := eng.Know().GetDocument(docID); gErr == nil && found && len(curDoc.Versions) > 0 {
					currentContent = curDoc.Versions[len(curDoc.Versions)-1].Content
				}
				enriched := currentContent + translated.String()
				_, _ = eng.Know().UpdateDocument(docID, memory.KnowledgeDocumentUpdateInput{
					Content:    &enriched,
					ChangeNote: fmt.Sprintf("Auto-translated %s → English (%s, %d section(s))", sourceLang, model, doneCount),
				})
			}
		}

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			if ctx.Err() != nil {
				j.Status = "cancelled"
				j.Message = fmt.Sprintf("Translation cancelled (%d/%d sections done)", doneCount, len(chunks))
			} else if doneCount == 0 && len(errs) > 0 {
				j.Status = "failed"
				j.Error = strings.Join(errs, "; ")
				j.Message = "English translation failed"
			} else {
				j.Status = "succeeded"
				j.Progress = 100
				j.Message = fmt.Sprintf("Translated %d/%d %s section(s) to English in %s via %s", doneCount, len(chunks), sourceLang, collection, model)
			}
			j.FinishedAt = time.Now().UTC()
		})
	}()

	return job, nil
}

func callOllamaTranslate(ctx context.Context, endpoint, model, sourceLang, chunk string) (string, error) {
	return callOllamaTranslateToLanguage(ctx, endpoint, model, sourceLang, "English", chunk)
}

func callOllamaTranslateToLanguage(ctx context.Context, endpoint, model, sourceLang, targetLang, chunk string) (string, error) {
	if strings.TrimSpace(targetLang) == "" {
		targetLang = "English"
	}
	reqPayload := map[string]any{
		"model":  model,
		"stream": false,
		"messages": []map[string]any{
			{
				"role":    "system",
				"content": fmt.Sprintf("You are a precise technical and web translator. Translate the following %s document/web page excerpt into clear, natural %s. Preserve Markdown headings, bullet lists, tables, pin numbers, part numbers, commands, URLs, and units verbatim. Output ONLY the %s translation with no commentary.", sourceLang, targetLang, targetLang),
			},
			{
				"role":    "user",
				"content": chunk,
			},
		},
		"options": map[string]any{
			"temperature": 0.1,
			"num_predict": 1400,
		},
	}
	raw, err := json.Marshal(reqPayload)
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(cctx, http.MethodPost, strings.TrimRight(endpoint, "/")+"/api/chat", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 185 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ollama translate HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var parsed struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	text := strings.TrimSpace(parsed.Message.Content)
	if text == "" {
		return "", errors.New("translator returned empty text")
	}
	return text, nil
}

// ListVisionIntakeJobs returns recent knowledge.vision & knowledge.translate 2nd-pass jobs.
func (s *Service) ListVisionIntakeJobs(limit int) []jobs.Job {
	if s == nil || s.Jobs == nil {
		return []jobs.Job{}
	}
	if limit <= 0 {
		limit = 20
	}
	all := s.Jobs.List("", 0)
	out := make([]jobs.Job, 0, limit)
	for _, j := range all {
		if j.Type != "knowledge.vision" && j.Type != "knowledge.translate" {
			continue
		}
		out = append(out, j)
		if len(out) >= limit {
			break
		}
	}
	return out
}
