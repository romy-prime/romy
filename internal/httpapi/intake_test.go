package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"romy/internal/app"
)

func TestUniversalVividIntakeHTTPAPI(t *testing.T) {
	dir := t.TempDir()
	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	handler := New(svc, nil)

	// 1. Check capabilities endpoint.
	capReq := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/intake/capabilities", nil)
	capRec := httptest.NewRecorder()
	handler.ServeHTTP(capRec, capReq)
	if capRec.Code != http.StatusOK || !strings.Contains(capRec.Body.String(), `"stl_builtin":true`) {
		t.Fatalf("GET intake capabilities failed: %d %s", capRec.Code, capRec.Body.String())
	}

	// 2. Upload both a Markdown file (reduced) AND an STL 3D mesh (vivid + 3D preview!).
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("collection", "engineering")
	_ = mw.WriteField("storage_policy", "auto")
	_ = mw.WriteField("vision_pass", "false")

	fw1, _ := mw.CreateFormFile("files", "gentoo_notes.md")
	_, _ = fw1.Write([]byte("# Gentoo Handbook Clip\n\nUse `emerge --ask --changed-use @world` to rebuild cleanly.\n"))

	fw2, _ := mw.CreateFormFile("files", "fan_mount.stl")
	_, _ = fw2.Write([]byte(`solid fan_mount
facet normal 0 0 1
  outer loop
    vertex 0 0 0
    vertex 40 0 0
    vertex 40 40 0
  endloop
endfacet
facet normal 0 1 0
  outer loop
    vertex 0 0 0
    vertex 40 0 0
    vertex 20 20 12
  endloop
endfacet
endsolid fan_mount
`))
	_ = mw.Close()

	upReq := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/intake/upload", &body)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upRec := httptest.NewRecorder()
	handler.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusCreated {
		t.Fatalf("POST intake upload failed: %d %s", upRec.Code, upRec.Body.String())
	}

	var parsed struct {
		OK      bool `json:"ok"`
		Reports []struct {
			Filename    string `json:"filename"`
			Category    string `json:"category"`
			StorageMode string `json:"storage_mode"`
			AssetID     string `json:"asset_id"`
			AssetURL    string `json:"asset_url"`
			PreviewURL  string `json:"preview_url"`
			Error       string `json:"error"`
		} `json:"reports"`
	}
	if err := json.Unmarshal(upRec.Body.Bytes(), &parsed); err != nil || len(parsed.Reports) != 2 {
		t.Fatalf("unexpected upload response: %s", upRec.Body.String())
	}
	if parsed.Reports[0].StorageMode != "reduced" || parsed.Reports[1].StorageMode != "vivid" || parsed.Reports[1].AssetID == "" {
		t.Fatalf("unexpected vivid/reduced storage decisions: %+v", parsed.Reports)
	}

	// 3. Verify vivid STL original AND 3D preview image are servable via GET /api/v1/knowledge/assets/{id}!
	origReq := httptest.NewRequest(http.MethodGet, parsed.Reports[1].AssetURL, nil)
	origRec := httptest.NewRecorder()
	handler.ServeHTTP(origRec, origReq)
	if origRec.Code != http.StatusOK || !strings.Contains(origRec.Body.String(), "solid fan_mount") {
		t.Fatalf("GET vivid STL asset failed: %d", origRec.Code)
	}

	prevReq := httptest.NewRequest(http.MethodGet, parsed.Reports[1].PreviewURL, nil)
	prevRec := httptest.NewRecorder()
	handler.ServeHTTP(prevRec, prevReq)
	if prevRec.Code != http.StatusOK || prevRec.Body.Len() < 100 {
		t.Fatalf("GET STL preview image failed: %d len=%d", prevRec.Code, prevRec.Body.Len())
	}

	// 4. Confirm both the clipped Markdown AND STL geometry are searchable in romy-know!
	sReq := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/search?collection=engineering&q=40.00+fan_mount", nil)
	sRec := httptest.NewRecorder()
	handler.ServeHTTP(sRec, sReq)
	if sRec.Code != http.StatusOK || !strings.Contains(sRec.Body.String(), "fan_mount") {
		t.Fatalf("expected STL geometry searchable in romy-know: %d %s", sRec.Code, sRec.Body.String())
	}

	// 5. Upload a .zip hardware project bundle containing source code + STL + README!
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	zf1, _ := zw.Create("sensor-pack/firmware/blink.ino")
	_, _ = zf1.Write([]byte("void setup() { pinMode(2, OUTPUT); }\nvoid loop() { digitalWrite(2, HIGH); }\n"))
	zf2, _ := zw.Create("sensor-pack/enclosure.stl")
	_, _ = zf2.Write([]byte("solid enc\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 30 0 0\nvertex 30 25 0\nendloop\nendfacet\nendsolid enc\n"))
	_ = zw.Close()

	var zBody bytes.Buffer
	zmw := multipart.NewWriter(&zBody)
	_ = zmw.WriteField("collection", "hardware-kits")
	_ = zmw.WriteField("storage_policy", "auto")
	_ = zmw.WriteField("vision_pass", "false")
	zfw, _ := zmw.CreateFormFile("files", "sensor-pack.zip")
	_, _ = zfw.Write(zbuf.Bytes())
	_ = zmw.Close()

	zReq := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/intake/upload", &zBody)
	zReq.Header.Set("Content-Type", zmw.FormDataContentType())
	zRec := httptest.NewRecorder()
	handler.ServeHTTP(zRec, zReq)
	if zRec.Code != http.StatusCreated || !strings.Contains(zRec.Body.String(), "sensor-pack/firmware/blink") || !strings.Contains(zRec.Body.String(), "sensor-pack/enclosure") {
		t.Fatalf("ZIP bundle upload failed: %d %s", zRec.Code, zRec.Body.String())
	}

	// 6. Verify Visual Gallery listing (/api/v1/knowledge/assets) + Document Viewer detail (versions + linked asset).
	gReq := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/assets?collection=engineering&category=cad", nil)
	gRec := httptest.NewRecorder()
	handler.ServeHTTP(gRec, gReq)
	if gRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/knowledge/assets failed: %d %s", gRec.Code, gRec.Body.String())
	}
	var gal struct {
		OK     bool `json:"ok"`
		Assets []struct {
			ID         string `json:"id"`
			Filename   string `json:"filename"`
			AssetURL   string `json:"asset_url"`
			PreviewURL string `json:"preview_url"`
			DocumentID string `json:"document_id"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(gRec.Body.Bytes(), &gal); err != nil {
		t.Fatalf("decode gallery response: %v", err)
	}
	if !gal.OK || len(gal.Assets) != 1 || gal.Assets[0].Filename != "fan_mount.stl" || gal.Assets[0].PreviewURL == "" {
		t.Fatalf("unexpected gallery assets: %+v", gal.Assets)
	}

	dReq := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/documents/"+gal.Assets[0].DocumentID, nil)
	dRec := httptest.NewRecorder()
	handler.ServeHTTP(dRec, dReq)
	if dRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/knowledge/documents/{id} failed: %d %s", dRec.Code, dRec.Body.String())
	}
	if !strings.Contains(dRec.Body.String(), `"versions"`) || !strings.Contains(dRec.Body.String(), `"asset"`) || !strings.Contains(dRec.Body.String(), gal.Assets[0].ID) {
		t.Fatalf("expected document detail to include versions and linked asset: %s", dRec.Body.String())
	}
}
