package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"romy/internal/app"
)

func TestVideoGenSheetsStoryboardAndKnowledgeSync(t *testing.T) {
	dir := t.TempDir()
	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	defer svc.Close(context.Background())

	handler := New(svc, nil)

	// 1. Create a canonical Character Sheet -> auto-indexes into romy-know!
	sheetPayload := `{"kind":"character","name":"Viki","collection":"video-bibles","appearance_prompt":"young woman with auburn hair in ponytail, olive utility jacket, brass goggles","style_preset":"cinematic"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/videogen/sheets", strings.NewReader(sheetPayload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/videogen/sheets failed: %d %s", rec.Code, rec.Body.String())
	}
	var shResp struct {
		OK    bool `json:"ok"`
		Sheet struct {
			ID             string `json:"id"`
			KnowledgeDocID string `json:"knowledge_doc_id"`
		} `json:"sheet"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &shResp); err != nil {
		t.Fatalf("decode sheet resp: %v", err)
	}
	if !shResp.OK || !strings.HasPrefix(shResp.Sheet.ID, "char-") || shResp.Sheet.KnowledgeDocID == "" {
		t.Fatalf("expected char-* sheet synced to romy-know, got %+v", shResp)
	}

	// 2. Upload a real tiny PNG reference portrait -> serves at /image AND appears in Visual Gallery!
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 80, B: 190, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)

	var mBody bytes.Buffer
	mw := multipart.NewWriter(&mBody)
	fw, _ := mw.CreateFormFile("file", "viki_ref.png")
	_, _ = fw.Write(pngBuf.Bytes())
	_ = mw.Close()

	upReq := httptest.NewRequest(http.MethodPost, "/api/v1/videogen/sheets/"+shResp.Sheet.ID+"/upload-image", &mBody)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upRec := httptest.NewRecorder()
	handler.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK || !strings.Contains(upRec.Body.String(), `"has_image":true`) {
		t.Fatalf("upload sheet image failed: %d %s", upRec.Code, upRec.Body.String())
	}

	imgReq := httptest.NewRequest(http.MethodGet, "/api/v1/videogen/sheets/"+shResp.Sheet.ID+"/image", nil)
	imgRec := httptest.NewRecorder()
	handler.ServeHTTP(imgRec, imgReq)
	if imgRec.Code != http.StatusOK || imgRec.Body.Len() < 40 {
		t.Fatalf("GET sheet image failed: %d len=%d", imgRec.Code, imgRec.Body.Len())
	}

	// Verify searchable in romy-know
	sReq := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/search?collection=video-bibles&q=brass+goggles", nil)
	sRec := httptest.NewRecorder()
	handler.ServeHTTP(sRec, sReq)
	if sRec.Code != http.StatusOK || !strings.Contains(sRec.Body.String(), "Viki") {
		t.Fatalf("expected character sheet searchable in romy-know: %d %s", sRec.Code, sRec.Body.String())
	}

	// 3. Plan a 3-shot consistent storyboard with Viki locked
	planBody, _ := json.Marshal(map[string]any{
		"idea":          "Viki repairs a glowing hoverbike in a rainy rooftop workshop",
		"shot_count":    3,
		"style_preset":  "cinematic",
		"character_ids": []string{shResp.Sheet.ID},
	})
	pReq := httptest.NewRequest(http.MethodPost, "/api/v1/videogen/storyboard/plan", bytes.NewReader(planBody))
	pReq.Header.Set("Content-Type", "application/json")
	pRec := httptest.NewRecorder()
	handler.ServeHTTP(pRec, pReq)
	if pRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/videogen/storyboard/plan failed: %d %s", pRec.Code, pRec.Body.String())
	}
	var pResp struct {
		OK    bool  `json:"ok"`
		Shots []any `json:"shots"`
	}
	_ = json.Unmarshal(pRec.Body.Bytes(), &pResp)
	if !pResp.OK || len(pResp.Shots) != 3 {
		t.Fatalf("expected 3 planned shots, got %s", pRec.Body.String())
	}
}
