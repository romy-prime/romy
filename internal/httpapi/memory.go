package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"romy/internal/memory"
)

func (s *Server) memoryStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"memory": s.app.MemoryStatus(ctx),
	})
}

func (s *Server) listMemoryRecords(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := memory.QueryFilter{
		Query:    strings.TrimSpace(q.Get("q")),
		Tier:     strings.TrimSpace(q.Get("tier")),
		Kind:     strings.TrimSpace(q.Get("kind")),
		Modality: strings.TrimSpace(q.Get("modality")),
		Limit:    100,
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			filter.Limit = n
		}
	}
	if raw := strings.TrimSpace(q.Get("pinned")); raw != "" {
		b := raw == "true" || raw == "1"
		filter.Pinned = &b
	}
	records, err := s.app.QueryMemoryRecords(filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"records": records,
	})
}

func (s *Server) createMemoryRecord(w http.ResponseWriter, r *http.Request) {
	// Allow up to 20 MiB for modality-preserving base64 image/media uploads.
	r.Body = http.MaxBytesReader(w, r.Body, 20<<20)
	var in memory.CreateRecordInput
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON request body: "+err.Error())
		return
	}
	detail, existed, err := s.app.CreateMemoryRecord(in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	status := http.StatusCreated
	if existed {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"ok":           true,
		"deduplicated": existed,
		"detail":       detail,
	})
}

func (s *Server) getMemoryRecord(w http.ResponseWriter, r *http.Request) {
	detail, found, err := s.app.GetMemoryRecord(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "memory record not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"detail": detail,
	})
}

func (s *Server) updateMemoryRecord(w http.ResponseWriter, r *http.Request) {
	var in memory.UpdateRecordInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.app.UpdateMemoryRecord(r.PathValue("id"), in)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"detail": updated,
	})
}

func (s *Server) deleteMemoryRecord(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteMemoryRecord(r.PathValue("id")); err != nil {
		code := http.StatusInternalServerError
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) getMemoryMedia(w http.ResponseWriter, r *http.Request) {
	variant := strings.TrimSpace(r.URL.Query().Get("variant"))
	data, mimeType, filename, err := s.app.ReadMemoryMedia(r.PathValue("media_id"), variant)
	if err != nil {
		code := http.StatusInternalServerError
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if filename != "" {
		w.Header().Set("Content-Disposition", `inline; filename="`+strings.ReplaceAll(filename, `"`, "")+`"`)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) recallMemory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query     string `json:"query"`
		SessionID string `json:"session_id,omitempty"`
		Limit     int    `json:"limit,omitempty"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	res := s.app.RecallContext(ctx, body.Query, body.SessionID, body.Limit)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"recall": res,
	})
}

func (s *Server) consolidateMemory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id,omitempty"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeBody(w, r, &body); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	rep, err := s.app.ConsolidateMemory(ctx, body.SessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"report": rep,
	})
}

func (s *Server) runMemoryLifecycle(w http.ResponseWriter, r *http.Request) {
	rep := s.app.RunMemoryLifecycle()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"report": rep,
	})
}

func (s *Server) listCurationQueue(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	jobs, err := s.app.ListCurationQueue(strings.TrimSpace(q.Get("status")), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"queue": jobs,
	})
}

func (s *Server) reviewCurationJob(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Decision string `json:"decision"` // approve or dismiss
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	job, committed, err := s.app.ReviewCurationJob(r.PathValue("id"), body.Decision)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"job":       job,
		"committed": committed,
	})
}

func (s *Server) knowledgeStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	adapters, layer := s.app.KnowledgeStatus(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"layer":    layer,
		"adapters": adapters,
	})
}

func (s *Server) listKnowledgeCollections(w http.ResponseWriter, r *http.Request) {
	cols, err := s.app.KnowledgeCollections()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"collections": cols,
	})
}

func (s *Server) upsertKnowledgeCollection(w http.ResponseWriter, r *http.Request) {
	var in memory.KnowledgeCollectionInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if pathName := strings.TrimSpace(r.PathValue("name")); pathName != "" && strings.TrimSpace(in.Name) == "" {
		in.Name = pathName
	}
	col, err := s.app.KnowledgeUpsertCollection(in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{
		"ok":         true,
		"collection": col,
	})
}

func (s *Server) deleteKnowledgeCollection(w http.ResponseWriter, r *http.Request) {
	if err := s.app.KnowledgeDeleteCollection(r.PathValue("name")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) updateKnowledgeDocument(w http.ResponseWriter, r *http.Request) {
	var in memory.KnowledgeDocumentUpdateInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	doc, err := s.app.KnowledgeUpdateDocument(r.PathValue("id"), in)
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	resp := map[string]any{
		"ok":       true,
		"document": doc,
	}
	if asset := s.app.FindKnowledgeAssetForDocument(doc); asset != nil {
		resp["asset"] = asset
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) deleteKnowledgeDocument(w http.ResponseWriter, r *http.Request) {
	if err := s.app.KnowledgeDeleteDocument(r.PathValue("id")); err != nil {
		code := http.StatusInternalServerError
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) ingestKnowledgeFolder(w http.ResponseWriter, r *http.Request) {
	var in memory.KnowledgeFolderIngestInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rep, err := s.app.KnowledgeIngestFolder(in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"report": rep,
	})
}

func (s *Server) listKnowledgeDocuments(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	docs, err := s.app.KnowledgeListDocuments(strings.TrimSpace(q.Get("collection")), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"documents": docs,
	})
}

func (s *Server) getKnowledgeDocument(w http.ResponseWriter, r *http.Request) {
	doc, found, err := s.app.KnowledgeGetDocument(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "knowledge document not found")
		return
	}
	resp := map[string]any{
		"ok":       true,
		"document": doc,
	}
	if asset := s.app.FindKnowledgeAssetForDocument(doc); asset != nil {
		resp["asset"] = asset
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) ingestKnowledge(w http.ResponseWriter, r *http.Request) {
	var in memory.KnowledgeIngestInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	doc, changed, err := s.app.KnowledgeIngest(in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	status := http.StatusCreated
	if !changed {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"ok":       true,
		"changed":  changed,
		"document": doc,
	})
}

func (s *Server) searchKnowledge(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	collection := strings.TrimSpace(q.Get("collection"))
	limit := 10
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	hits, err := s.app.KnowledgeSearch(ctx, query, collection, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"hits": hits,
	})
}
