package videogen

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Manager owns Romy's Video Generation & Long-Form Character/Scene Consistency Studio.
type Manager struct {
	mu          sync.RWMutex
	baseDir     string
	comfyURLFn  func() string
	httpClient  *http.Client
	sheets      map[string]*Sheet
	jobs        map[string]*Job
	cancels     map[string]context.CancelFunc
	lastStatus  *Status
	lastProbeAt time.Time
}

// NewManager creates a Video Generation Manager backed by baseDir (e.g. <stateDir>/videogen).
func NewManager(baseDir string, comfyURLFn func() string) *Manager {
	m := &Manager{
		baseDir:    baseDir,
		comfyURLFn: comfyURLFn,
		httpClient: &http.Client{Timeout: 45 * time.Second},
		sheets:     map[string]*Sheet{},
		jobs:       map[string]*Job{},
		cancels:    map[string]context.CancelFunc{},
	}
	if baseDir != "" {
		_ = os.MkdirAll(filepath.Join(baseDir, "sheets"), 0o755)
		_ = os.MkdirAll(filepath.Join(baseDir, "outputs"), 0o755)
		m.loadLocked()
	}
	return m
}

func (m *Manager) comfyURL() string {
	if m.comfyURLFn != nil {
		if u := strings.TrimRight(strings.TrimSpace(m.comfyURLFn()), "/"); u != "" {
			return u
		}
	}
	return "http://127.0.0.1:8188"
}

// InvalidateStatus discards cached discovery data after Romy starts or stops
// the managed ComfyUI process. The next capability request performs a fresh
// readiness and model inventory probe rather than reusing a stale down state.
func (m *Manager) InvalidateStatus() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.lastStatus = nil
	m.lastProbeAt = time.Time{}
	m.mu.Unlock()
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomSeed() int64 {
	n, err := rand.Int(rand.Reader, big.NewInt(1<<31-1))
	if err != nil {
		return time.Now().UnixNano() & 0x7fffffff
	}
	return n.Int64() + 1
}

func (m *Manager) sheetsFile() string { return filepath.Join(m.baseDir, "sheets.json") }
func (m *Manager) jobsFile() string   { return filepath.Join(m.baseDir, "jobs.json") }

func (m *Manager) loadLocked() {
	if raw, err := os.ReadFile(m.sheetsFile()); err == nil {
		var list []Sheet
		if json.Unmarshal(raw, &list) == nil {
			for i := range list {
				sh := list[i]
				m.refreshSheetMeta(&sh)
				m.sheets[sh.ID] = &sh
			}
		}
	}
	if raw, err := os.ReadFile(m.jobsFile()); err == nil {
		var list []Job
		if json.Unmarshal(raw, &list) == nil {
			for i := range list {
				j := list[i]
				if j.Status == "running" || j.Status == "queued" {
					j.Status = "failed"
					j.Error = "interrupted by romy-core restart"
					j.Message = "Interrupted by restart"
				}
				m.refreshJobURLs(&j)
				m.jobs[j.ID] = &j
			}
		}
	}
}

func (m *Manager) saveSheetsLocked() {
	if m.baseDir == "" {
		return
	}
	list := make([]Sheet, 0, len(m.sheets))
	for _, sh := range m.sheets {
		list = append(list, *sh)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	raw, _ := json.MarshalIndent(list, "", "  ")
	_ = os.WriteFile(m.sheetsFile(), raw, 0o600)
}

func (m *Manager) saveJobsLocked() {
	if m.baseDir == "" {
		return
	}
	list := make([]Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		list = append(list, *j)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	if len(list) > 60 {
		list = list[:60]
	}
	raw, _ := json.MarshalIndent(list, "", "  ")
	_ = os.WriteFile(m.jobsFile(), raw, 0o600)
}

func (m *Manager) refreshSheetMeta(sh *Sheet) {
	if sh == nil {
		return
	}
	if sh.ImagePath == "" && m.baseDir != "" {
		cand := filepath.Join(m.baseDir, "sheets", sh.ID+".png")
		if _, err := os.Stat(cand); err == nil {
			sh.ImagePath = cand
		}
	}
	if sh.ImagePath != "" {
		if st, err := os.Stat(sh.ImagePath); err == nil && st.Size() > 0 {
			sh.HasImage = true
			sh.ImageURL = fmt.Sprintf("/api/v1/videogen/sheets/%s/image?t=%d", sh.ID, st.ModTime().Unix())
			return
		}
	}
	sh.HasImage = false
	sh.ImageURL = ""
}

func isMP4Header(header []byte) bool {
	if len(header) < 12 || string(header[4:8]) != "ftyp" {
		return false
	}
	boxSize := uint32(header[0])<<24 | uint32(header[1])<<16 | uint32(header[2])<<8 | uint32(header[3])
	return boxSize >= 8
}

func isMP4File(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	header := make([]byte, 12)
	if _, err := io.ReadFull(f, header); err != nil {
		return false
	}
	return isMP4Header(header)
}

func (m *Manager) refreshJobURLs(j *Job) {
	if j == nil {
		return
	}
	if j.FinalVideoPath == "" && m.baseDir != "" {
		cand := filepath.Join(m.baseDir, "outputs", j.ID, "final_movie.mp4")
		if _, err := os.Stat(cand); err == nil {
			j.FinalVideoPath = cand
		}
	}
	if j.FinalVideoPath != "" && isMP4File(j.FinalVideoPath) {
		j.HasFinalVideo = true
		j.FinalVideoURL = fmt.Sprintf("/api/v1/videogen/jobs/%s/final.mp4", j.ID)
	} else {
		j.HasFinalVideo = false
		j.FinalVideoURL = ""
	}
	for i := range j.Shots {
		sh := &j.Shots[i]
		if sh.KeyframePath == "" && m.baseDir != "" {
			cand := filepath.Join(m.baseDir, "outputs", j.ID, fmt.Sprintf("shot_%02d_keyframe.png", i))
			if _, err := os.Stat(cand); err == nil {
				sh.KeyframePath = cand
			}
		}
		if sh.KeyframePath != "" {
			if st, err := os.Stat(sh.KeyframePath); err == nil && st.Size() > 0 {
				sh.HasKeyframe = true
				sh.KeyframeURL = fmt.Sprintf("/api/v1/videogen/jobs/%s/shots/%d/keyframe", j.ID, i)
			}
		}
		if sh.VideoPath == "" && m.baseDir != "" {
			cand := filepath.Join(m.baseDir, "outputs", j.ID, fmt.Sprintf("shot_%02d.mp4", i))
			if _, err := os.Stat(cand); err == nil {
				sh.VideoPath = cand
			}
		}
		if sh.VideoPath != "" {
			if st, err := os.Stat(sh.VideoPath); err == nil && st.Size() > 0 {
				sh.HasVideo = true
				sh.VideoURL = fmt.Sprintf("/api/v1/videogen/jobs/%s/shots/%d/video", j.ID, i)
			}
		}
	}
}

// ProbeStatus queries ComfyUI's /system_stats and /object_info to auto-discover
// installed Wan 2.1, Flux Kontext, Flux Schnell, CausVid, CLIP Vision, and MMAudio models.
func (m *Manager) ProbeStatus(ctx context.Context) Status {
	comfy := m.comfyURL()
	m.mu.RLock()
	if m.lastStatus != nil && m.lastStatus.ComfyURL == comfy && time.Since(m.lastProbeAt) < 12*time.Second {
		st := *m.lastStatus
		m.mu.RUnlock()
		return st
	}
	m.mu.RUnlock()

	st := Status{
		ComfyURL:  comfy,
		HasFFmpeg: func() bool { _, err := exec.LookPath("ffmpeg"); return err == nil }(),
	}

	probeClient := &http.Client{Timeout: 4 * time.Second}
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, comfy+"/system_stats", nil); err == nil {
		if resp, err := probeClient.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				st.ComfyReachable = true
				var stats struct {
					System struct {
						ComfyUIVersion string `json:"comfyui_version"`
					} `json:"system"`
				}
				_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&stats)
				st.ComfyVersion = stats.System.ComfyUIVersion
			}
		}
	}

	if !st.ComfyReachable {
		st.Note = fmt.Sprintf("ComfyUI is not reachable at %s. When a Romy-managed ComfyUI runtime is configured, Romy starts it automatically when a video capability is requested.", comfy)
		m.mu.Lock()
		m.lastStatus = &st
		m.lastProbeAt = time.Now()
		m.mu.Unlock()
		return st
	}

	// Probe exact model choices from ComfyUI's live /object_info
	infoClient := &http.Client{Timeout: 8 * time.Second}
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, comfy+"/object_info", nil); err == nil {
		if resp, err := infoClient.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var objInfo map[string]struct {
					Input struct {
						Required map[string][]any `json:"required"`
					} `json:"input"`
				}
				if json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&objInfo) == nil {
					choices := func(node, field string) []string {
						n, ok := objInfo[node]
						if !ok {
							return nil
						}
						arr, ok := n.Input.Required[field]
						if !ok || len(arr) == 0 {
							return nil
						}
						rawList, ok := arr[0].([]any)
						if !ok {
							return nil
						}
						out := make([]string, 0, len(rawList))
						for _, item := range rawList {
							if s, ok := item.(string); ok {
								out = append(out, s)
							}
						}
						return out
					}
					findMatch := func(list []string, subs ...string) string {
						for _, item := range list {
							low := strings.ToLower(item)
							matched := true
							for _, sub := range subs {
								if !strings.Contains(low, sub) {
									matched = false
									break
								}
							}
							if matched {
								return item
							}
						}
						return ""
					}

					ggufUnets := choices("UnetLoaderGGUF", "unet_name")
					stdUnets := choices("UNETLoader", "unet_name")
					loras := choices("LoraLoaderModelOnly", "lora_name")
					vaes := choices("VAELoader", "vae_name")
					clips := choices("CLIPLoader", "clip_name")
					dualClips := choices("DualCLIPLoader", "clip_name1")
					clipVisions := choices("CLIPVisionLoader", "clip_name")
					mmModels := choices("MMAudioModelLoader", "mmaudio_model")
					mmVaes := choices("MMAudioFeatureUtilsLoader", "vae_model")

					st.FluxSchnellModel = findMatch(ggufUnets, "flux", "schnell")
					st.HasFluxSchnell = st.FluxSchnellModel != ""
					st.FluxKontextModel = findMatch(ggufUnets, "flux", "kontext")
					st.HasFluxKontext = st.FluxKontextModel != ""
					st.WanI2VModel = findMatch(ggufUnets, "wan", "i2v")
					if st.WanI2VModel == "" {
						st.WanI2VModel = findMatch(stdUnets, "wan", "i2v")
					}
					st.HasWanI2V14B = st.WanI2VModel != ""
					st.WanT2VModel = findMatch(stdUnets, "wan", "t2v")
					if st.WanT2VModel == "" {
						st.WanT2VModel = findMatch(ggufUnets, "wan", "t2v")
					}
					st.HasWanT2V13B = st.WanT2VModel != ""
					st.CausVid13BLoRA = findMatch(loras, "causvid", "1_3b")
					if st.CausVid13BLoRA == "" {
						st.CausVid13BLoRA = findMatch(loras, "causvid", "1.3b")
					}
					st.HasCausVid13B = st.CausVid13BLoRA != ""
					st.CausVid14BLoRA = findMatch(loras, "causvid", "14b")
					st.HasCausVid14B = st.CausVid14BLoRA != ""
					st.WanVAE = findMatch(vaes, "wan")
					st.FluxVAE = findMatch(vaes, "ae.")
					st.WanCLIP = findMatch(clips, "umt5")
					st.FluxCLIP1 = findMatch(dualClips, "clip_l")
					st.FluxCLIP2 = findMatch(dualClips, "t5xxl")
					st.CLIPVisionModel = findMatch(clipVisions, "clip_vision")
					st.HasCLIPVision = st.CLIPVisionModel != ""
					st.MMAudioModel = findMatch(mmModels, "mmaudio_large")
					st.MMAudioVAE = findMatch(mmVaes, "mmaudio_vae")
					st.MMAudioSynch = findMatch(mmVaes, "synchformer")
					st.MMAudioCLIP = findMatch(mmVaes, "clip")
					st.HasMMAudio = st.MMAudioModel != "" && st.MMAudioVAE != "" && st.MMAudioSynch != "" && st.MMAudioCLIP != ""
					_, st.HasVHSCombine = objInfo["VHS_VideoCombine"]
				}
			}
		}
	}

	st.Ready = st.ComfyReachable && (st.HasWanI2V14B || st.HasWanT2V13B)
	if st.Ready {
		parts := []string{}
		if st.HasFluxKontext {
			parts = append(parts, "Flux Kontext Character Lock")
		}
		if st.HasWanI2V14B {
			parts = append(parts, "Wan 2.1 14B I2V")
		}
		if st.HasWanT2V13B {
			parts = append(parts, "Wan 2.1 1.3B T2V")
		}
		if st.HasCausVid14B || st.HasCausVid13B {
			parts = append(parts, "CausVid Fast LoRA")
		}
		if st.HasMMAudio {
			parts = append(parts, "MMAudio 44k Foley")
		}
		st.Note = "Ready via ComfyUI " + st.ComfyVersion + " (" + strings.Join(parts, " + ") + ")."
	} else {
		st.Note = "ComfyUI reachable, but Wan 2.1 video checkpoints were not detected in /object_info."
	}

	m.mu.Lock()
	m.lastStatus = &st
	m.lastProbeAt = time.Now()
	m.mu.Unlock()
	return st
}

// ==================== CANONICAL CHARACTER & SCENE SHEETS ====================

func (m *Manager) ListSheets(kind string) []Sheet {
	m.mu.RLock()
	defer m.mu.RUnlock()
	k := strings.ToLower(strings.TrimSpace(kind))
	out := make([]Sheet, 0, len(m.sheets))
	for _, sh := range m.sheets {
		if k != "" && sh.Kind != k {
			continue
		}
		cp := *sh
		m.refreshSheetMeta(&cp)
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

func (m *Manager) GetSheet(id string) (Sheet, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sh, ok := m.sheets[strings.TrimSpace(id)]
	if !ok {
		return Sheet{}, false
	}
	cp := *sh
	m.refreshSheetMeta(&cp)
	return cp, true
}

func (m *Manager) UpsertSheet(req UpsertSheetRequest) (Sheet, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind != "character" && kind != "scene" {
		kind = "character"
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return Sheet{}, errors.New("sheet name is required")
	}
	appearance := strings.TrimSpace(req.AppearancePrompt)
	if appearance == "" {
		return Sheet{}, errors.New("canonical appearance_prompt is required")
	}
	col := strings.TrimSpace(req.Collection)
	if col == "" {
		col = "video-bibles"
	}
	style := strings.TrimSpace(req.StylePreset)
	if style == "" {
		style = "cinematic"
	}

	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()

	id := strings.TrimSpace(req.ID)
	var sh *Sheet
	if id != "" {
		sh = m.sheets[id]
	}
	if sh == nil {
		prefix := "char-"
		if kind == "scene" {
			prefix = "scene-"
		}
		id = prefix + randomHex(6)
		seed := req.Seed
		if seed <= 0 {
			seed = randomSeed()
		}
		sh = &Sheet{
			ID:        id,
			Kind:      kind,
			Seed:      seed,
			CreatedAt: now,
		}
		m.sheets[id] = sh
	} else if req.Seed > 0 {
		sh.Seed = req.Seed
	}
	sh.Kind = kind
	sh.Name = name
	sh.Collection = col
	sh.Description = strings.TrimSpace(req.Description)
	sh.AppearancePrompt = appearance
	sh.NegativePrompt = strings.TrimSpace(req.NegativePrompt)
	sh.StylePreset = style
	sh.UpdatedAt = now
	m.refreshSheetMeta(sh)
	m.saveSheetsLocked()
	return *sh, nil
}

func (m *Manager) SetSheetKnowledgeLinks(id, docID, assetID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sh, ok := m.sheets[id]; ok {
		if docID != "" {
			sh.KnowledgeDocID = docID
		}
		if assetID != "" {
			sh.AssetID = assetID
		}
		sh.UpdatedAt = time.Now().UTC()
		m.saveSheetsLocked()
	}
}

func (m *Manager) DeleteSheet(id string) error {
	id = strings.TrimSpace(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	sh, ok := m.sheets[id]
	if !ok {
		return errors.New("sheet not found")
	}
	if sh.ImagePath != "" {
		_ = os.Remove(sh.ImagePath)
	}
	delete(m.sheets, id)
	m.saveSheetsLocked()
	return nil
}

func (m *Manager) SaveSheetImage(id string, pngOrImgBytes []byte) (Sheet, error) {
	if len(pngOrImgBytes) == 0 {
		return Sheet{}, errors.New("image payload is empty")
	}
	m.mu.Lock()
	sh, ok := m.sheets[strings.TrimSpace(id)]
	if !ok {
		m.mu.Unlock()
		return Sheet{}, errors.New("sheet not found")
	}
	outDir := filepath.Join(m.baseDir, "sheets")
	_ = os.MkdirAll(outDir, 0o755)
	dest := filepath.Join(outDir, sh.ID+".png")
	if err := os.WriteFile(dest, pngOrImgBytes, 0o644); err != nil {
		m.mu.Unlock()
		return Sheet{}, err
	}
	sh.ImagePath = dest
	sh.ComfyImageName = "" // force re-upload next time
	sh.UpdatedAt = time.Now().UTC()
	m.refreshSheetMeta(sh)
	m.saveSheetsLocked()
	cp := *sh
	m.mu.Unlock()
	return cp, nil
}

func (m *Manager) SheetImagePath(id string) (string, error) {
	sh, ok := m.GetSheet(id)
	if !ok || !sh.HasImage || sh.ImagePath == "" {
		return "", errors.New("sheet image not found")
	}
	return sh.ImagePath, nil
}

// GenerateSheetImage renders a crisp canonical reference portrait or environment plate
// via Flux.1 Schnell on ComfyUI and attaches it to the sheet.
func (m *Manager) GenerateSheetImage(ctx context.Context, id string) (Sheet, []byte, error) {
	sh, ok := m.GetSheet(id)
	if !ok {
		return Sheet{}, nil, errors.New("sheet not found")
	}
	st := m.ProbeStatus(ctx)
	if !st.ComfyReachable || !st.HasFluxSchnell {
		return Sheet{}, nil, errors.New("ComfyUI Flux.1 Schnell model is not reachable; upload a reference image or start ComfyUI")
	}

	var prompt string
	var w, h int
	if sh.Kind == "scene" {
		w, h = 832, 480
		prompt = fmt.Sprintf("Wide establishing cinema environment plate of %s: %s. Empty scene reference sheet, consistent architecture and lighting. %s", sh.Name, sh.AppearancePrompt, StyleSuffix(sh.StylePreset))
	} else {
		w, h = 768, 768
		prompt = fmt.Sprintf("Clean studio character reference portrait of %s: %s. Front-facing medium close-up, crisp facial features, neutral studio backdrop for identity locking. %s", sh.Name, sh.AppearancePrompt, StyleSuffix(sh.StylePreset))
	}

	wf := BuildFluxSchnellSheetWorkflow(st, prompt, w, h, sh.Seed, "romy_sheet_"+sh.ID)
	art, err := m.executeComfyWorkflow(ctx, wf, "image")
	if err != nil {
		return Sheet{}, nil, fmt.Errorf("generate reference sheet: %w", err)
	}
	imgBytes, err := m.downloadComfyArtifact(ctx, art)
	if err != nil {
		return Sheet{}, nil, err
	}
	updated, err := m.SaveSheetImage(sh.ID, imgBytes)
	if err != nil {
		return Sheet{}, nil, err
	}
	return updated, imgBytes, nil
}

// ==================== MULTI-SHOT VIDEO GENERATION JOBS ====================

func (m *Manager) ListJobs() []Job {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		cp := *j
		cp.Shots = append([]ShotResult(nil), j.Shots...)
		m.refreshJobURLs(&cp)
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (m *Manager) GetJob(id string) (Job, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	j, ok := m.jobs[strings.TrimSpace(id)]
	if !ok {
		return Job{}, false
	}
	cp := *j
	cp.Shots = append([]ShotResult(nil), j.Shots...)
	m.refreshJobURLs(&cp)
	return cp, true
}

func (m *Manager) StartJob(req StartJobRequest, onProgress ProgressCallback) (Job, error) {
	if len(req.Shots) == 0 {
		return Job{}, errors.New("at least one storyboard shot is required")
	}
	if len(req.Shots) > 12 {
		return Job{}, errors.New("maximum 12 shots per storyboard render")
	}

	engine := strings.ToLower(strings.TrimSpace(req.Engine))
	if engine == "" {
		engine = "auto"
	}
	w := req.Width
	if w <= 0 {
		w = 832
	}
	h := req.Height
	if h <= 0 {
		h = 480
	}
	// Wan 2.1 requires dimensions divisible by 16
	w = (w / 16) * 16
	h = (h / 16) * 16
	if w < 256 {
		w = 256
	}
	if h < 256 {
		h = 256
	}
	fps := req.FPS
	if fps <= 0 {
		fps = 16
	}
	useCausVid := true
	if req.UseCausVid != nil {
		useCausVid = *req.UseCausVid
	}
	genAudio := false
	if req.GenerateAudio != nil {
		genAudio = *req.GenerateAudio
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSpace(req.Shots[0].Title)
	}
	if title == "" {
		p := strings.TrimSpace(req.Shots[0].Prompt)
		if len(p) > 48 {
			p = p[:48] + "…"
		}
		title = p
	}
	if title == "" {
		title = "Untitled Storyboard Film"
	}

	now := time.Now().UTC()
	id := "vgen-" + randomHex(6)

	shots := make([]ShotResult, 0, len(req.Shots))
	for i, s := range req.Shots {
		if strings.TrimSpace(s.Prompt) == "" {
			return Job{}, fmt.Errorf("shot %d prompt is required", i+1)
		}
		mode := strings.ToLower(strings.TrimSpace(s.ContinuityMode))
		switch mode {
		case "kontext_lock", "chain_last_frame", "fresh_t2v":
		default:
			if i > 0 && len(s.CharacterIDs) == 0 && s.SceneID == "" {
				mode = "chain_last_frame"
			} else {
				mode = "kontext_lock"
			}
		}
		dur := s.DurationSec
		if dur <= 0 {
			dur = 3.0
		}
		frames := FramesForDuration(dur, fps)
		seed := s.Seed
		if seed <= 0 {
			seed = randomSeed()
		}
		stitle := strings.TrimSpace(s.Title)
		if stitle == "" {
			stitle = fmt.Sprintf("Shot %d", i+1)
		}
		// Resolve linked canonical character/scene sheets from store
		chars := make([]Sheet, 0, len(s.CharacterIDs))
		for _, cid := range s.CharacterIDs {
			if sh, ok := m.GetSheet(cid); ok {
				chars = append(chars, sh)
			}
		}
		var scenePtr *Sheet
		if s.SceneID != "" {
			if sh, ok := m.GetSheet(s.SceneID); ok {
				scenePtr = &sh
			}
		}
		resolved := BuildCanonicalShotPrompt(s, chars, scenePtr, req.StylePreset)
		shots = append(shots, ShotResult{
			Index:          i,
			Title:          stitle,
			Prompt:         strings.TrimSpace(s.Prompt),
			ResolvedPrompt: resolved,
			CameraMotion:   strings.TrimSpace(s.CameraMotion),
			ContinuityMode: mode,
			DurationSec:    float64(frames) / float64(fps),
			Frames:         frames,
			CharacterIDs:   append([]string(nil), s.CharacterIDs...),
			SceneID:        strings.TrimSpace(s.SceneID),
			AudioPrompt:    strings.TrimSpace(s.AudioPrompt),
			Seed:           seed,
			Status:         "pending",
		})
	}

	job := &Job{
		ID:             id,
		Title:          title,
		Status:         "running",
		Engine:         engine,
		StylePreset:    strings.TrimSpace(req.StylePreset),
		NegativePrompt: strings.TrimSpace(req.NegativePrompt),
		Width:          w,
		Height:         h,
		FPS:            fps,
		UseCausVid:     useCausVid,
		GenerateAudio:  genAudio,
		ShotsTotal:     len(shots),
		ShotsDone:      0,
		CurrentShot:    0,
		Percent:        2,
		Message:        fmt.Sprintf("Queued %d-shot consistent storyboard render…", len(shots)),
		Shots:          shots,
		CreatedAt:      now,
		UpdatedAt:      now,
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.jobs[id] = job
	m.cancels[id] = cancel
	m.saveJobsLocked()
	cp := *job
	cp.Shots = append([]ShotResult(nil), job.Shots...)
	m.mu.Unlock()

	if onProgress != nil {
		onProgress(cp)
	}
	go m.runJob(ctx, id, onProgress)
	return cp, nil
}

func (m *Manager) CancelJob(id string) (Job, error) {
	id = strings.TrimSpace(id)
	m.mu.Lock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return Job{}, errors.New("video generation job not found")
	}
	cancel := m.cancels[id]
	if j.Status == "running" || j.Status == "queued" {
		now := time.Now().UTC()
		j.Status = "cancelled"
		j.Message = "Cancelled by user"
		j.FinishedAt = &now
		j.UpdatedAt = now
		m.saveJobsLocked()
	}
	cp := *j
	cp.Shots = append([]ShotResult(nil), j.Shots...)
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	go m.interruptComfy()
	return cp, nil
}

func (m *Manager) ShotFilePath(jobID string, shotIndex int, kind string) (string, error) {
	j, ok := m.GetJob(jobID)
	if !ok {
		return "", errors.New("job not found")
	}
	if kind == "final" {
		if j.FinalVideoPath == "" || !j.HasFinalVideo || !isMP4File(j.FinalVideoPath) {
			return "", errors.New("verified final MP4 is not ready")
		}
		return j.FinalVideoPath, nil
	}
	if shotIndex < 0 || shotIndex >= len(j.Shots) {
		return "", errors.New("shot index out of range")
	}
	sh := j.Shots[shotIndex]
	switch kind {
	case "video":
		if sh.VideoPath == "" {
			return "", errors.New("shot video not ready")
		}
		return sh.VideoPath, nil
	case "keyframe":
		if sh.KeyframePath == "" {
			return "", errors.New("shot keyframe not available")
		}
		return sh.KeyframePath, nil
	default:
		return "", errors.New("unknown artifact kind")
	}
}

func (m *Manager) updateJob(id string, onProgress ProgressCallback, fn func(j *Job)) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	fn(j)
	j.UpdatedAt = time.Now().UTC()
	m.refreshJobURLs(j)
	m.saveJobsLocked()
	cp := *j
	cp.Shots = append([]ShotResult(nil), j.Shots...)
	m.mu.Unlock()

	if onProgress != nil {
		onProgress(cp)
	}
}

func (m *Manager) runJob(ctx context.Context, jobID string, onProgress ProgressCallback) {
	defer func() {
		m.mu.Lock()
		delete(m.cancels, jobID)
		m.mu.Unlock()
	}()

	st := m.ProbeStatus(ctx)
	if !st.Ready {
		m.updateJob(jobID, onProgress, func(j *Job) {
			now := time.Now().UTC()
			j.Status = "failed"
			j.Error = st.Note
			j.Message = st.Note
			j.FinishedAt = &now
		})
		return
	}

	jobDir := filepath.Join(m.baseDir, "outputs", jobID)
	_ = os.MkdirAll(jobDir, 0o755)

	jSnap, ok := m.GetJob(jobID)
	if !ok {
		return
	}

	prevLastFramePath := ""
	shotVideos := make([]string, 0, len(jSnap.Shots))

	for i, shot := range jSnap.Shots {
		if ctx.Err() != nil {
			return
		}
		shotStart := time.Now()
		basePct := (float64(i) / float64(len(jSnap.Shots))) * 92.0
		stepSpan := 92.0 / float64(len(jSnap.Shots))

		// Stage 1: Resolve start_image for I2V consistency (chain_last_frame OR Flux Kontext lock OR sheet direct)
		var startImageComfyName string
		var keyframeLocal string

		wantI2V := jSnap.Engine != "wan21_t2v_13b" && shot.ContinuityMode != "fresh_t2v" && st.HasWanI2V14B

		if wantI2V && shot.ContinuityMode == "chain_last_frame" && prevLastFramePath != "" {
			m.updateJob(jobID, onProgress, func(j *Job) {
				j.CurrentShot = i
				j.Shots[i].Status = "keyframe"
				j.Percent = basePct + stepSpan*0.15
				j.Message = fmt.Sprintf("Shot %d/%d: chaining exact last frame from Shot %d…", i+1, len(j.Shots), i)
			})
			uploaded, err := m.uploadImageToComfy(ctx, prevLastFramePath, fmt.Sprintf("%s_chain_%02d.png", jobID, i))
			if err == nil {
				startImageComfyName = uploaded
				keyframeLocal = filepath.Join(jobDir, fmt.Sprintf("shot_%02d_keyframe.png", i))
				if raw, rErr := os.ReadFile(prevLastFramePath); rErr == nil {
					_ = os.WriteFile(keyframeLocal, raw, 0o644)
				}
			}
		}

		// If not chained from previous shot, lock via primary Character or Scene Reference Sheet!
		if wantI2V && startImageComfyName == "" {
			refPath := m.findPrimaryReferenceImage(shot)
			if refPath != "" {
				uploadedRef, err := m.uploadImageToComfy(ctx, refPath, fmt.Sprintf("%s_ref_%02d.png", jobID, i))
				if err == nil {
					if st.HasFluxKontext && shot.ContinuityMode == "kontext_lock" {
						m.updateJob(jobID, onProgress, func(j *Job) {
							j.CurrentShot = i
							j.Shots[i].Status = "keyframe"
							j.Percent = basePct + stepSpan*0.20
							j.Message = fmt.Sprintf("Shot %d/%d: Flux Kontext locking character/scene keyframe…", i+1, len(j.Shots))
						})
						kwf := BuildFluxKontextKeyframeWorkflow(st, uploadedRef, shot.ResolvedPrompt, jSnap.Width, jSnap.Height, shot.Seed, fmt.Sprintf("romy_kf_%s_%02d", jobID, i))
						if art, kErr := m.executeComfyWorkflow(ctx, kwf, "image"); kErr == nil {
							if kfBytes, dErr := m.downloadComfyArtifact(ctx, art); dErr == nil {
								keyframeLocal = filepath.Join(jobDir, fmt.Sprintf("shot_%02d_keyframe.png", i))
								if os.WriteFile(keyframeLocal, kfBytes, 0o644) == nil {
									if kfUp, uErr := m.uploadImageToComfy(ctx, keyframeLocal, fmt.Sprintf("%s_kf_%02d.png", jobID, i)); uErr == nil {
										startImageComfyName = kfUp
									}
								}
							}
						}
					}
					if startImageComfyName == "" {
						startImageComfyName = uploadedRef
						keyframeLocal = filepath.Join(jobDir, fmt.Sprintf("shot_%02d_keyframe.png", i))
						if raw, rErr := os.ReadFile(refPath); rErr == nil {
							_ = os.WriteFile(keyframeLocal, raw, 0o644)
						}
					}
				}
			}
		}

		// Stage 2: Render video shot via Wan 2.1 (14B I2V or 1.3B T2V) + CausVid + optional MMAudio
		engineLabel := "wan2.1-t2v-1.3b"
		if startImageComfyName != "" && st.HasWanI2V14B {
			engineLabel = "wan2.1-i2v-14b"
		}
		if jSnap.UseCausVid {
			engineLabel += "+causvid"
		}
		if jSnap.GenerateAudio && st.HasMMAudio {
			engineLabel += "+mmaudio"
		}

		m.updateJob(jobID, onProgress, func(j *Job) {
			j.CurrentShot = i
			j.Shots[i].Status = "rendering"
			j.Shots[i].EngineUsed = engineLabel
			if keyframeLocal != "" {
				j.Shots[i].KeyframePath = keyframeLocal
			}
			j.Percent = basePct + stepSpan*0.42
			j.Message = fmt.Sprintf("Shot %d/%d: rendering %d frames (%s)…", i+1, len(j.Shots), shot.Frames, engineLabel)
		})

		vwf := BuildWan21VideoWorkflow(st, WanVideoParams{
			StartImageName: startImageComfyName,
			Prompt:         shot.ResolvedPrompt,
			NegativePrompt: jSnap.NegativePrompt,
			AudioPrompt:    shot.AudioPrompt,
			Width:          jSnap.Width,
			Height:         jSnap.Height,
			Frames:         shot.Frames,
			FPS:            jSnap.FPS,
			Seed:           shot.Seed,
			UseCausVid:     jSnap.UseCausVid,
			GenerateAudio:  jSnap.GenerateAudio,
			Prefix:         fmt.Sprintf("romy_shot_%s_%02d", jobID, i),
		})

		art, err := m.executeComfyWorkflow(ctx, vwf, "video")
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			m.updateJob(jobID, onProgress, func(j *Job) {
				now := time.Now().UTC()
				j.Shots[i].Status = "failed"
				j.Shots[i].Error = err.Error()
				j.Status = "failed"
				j.Error = fmt.Sprintf("shot %d failed: %v", i+1, err)
				j.Message = j.Error
				j.FinishedAt = &now
			})
			return
		}

		vidBytes, err := m.downloadComfyArtifact(ctx, art)
		if err != nil {
			m.updateJob(jobID, onProgress, func(j *Job) {
				now := time.Now().UTC()
				j.Shots[i].Status = "failed"
				j.Shots[i].Error = err.Error()
				j.Status = "failed"
				j.Error = fmt.Sprintf("download shot %d video: %v", i+1, err)
				j.Message = j.Error
				j.FinishedAt = &now
			})
			return
		}

		if !isMP4Header(vidBytes) {
			m.updateJob(jobID, onProgress, func(j *Job) {
				now := time.Now().UTC()
				j.Shots[i].Status = "failed"
				j.Shots[i].Error = "ComfyUI returned an artifact without an MP4 container header"
				j.Status = "failed"
				j.Error = fmt.Sprintf("shot %d output is not an MP4 video artifact", i+1)
				j.Message = j.Error
				j.FinishedAt = &now
			})
			return
		}

		shotPath := filepath.Join(jobDir, fmt.Sprintf("shot_%02d.mp4", i))
		if err := os.WriteFile(shotPath, vidBytes, 0o644); err != nil {
			m.updateJob(jobID, onProgress, func(j *Job) {
				now := time.Now().UTC()
				j.Status = "failed"
				j.Error = err.Error()
				j.Message = err.Error()
				j.FinishedAt = &now
			})
			return
		}
		shotVideos = append(shotVideos, shotPath)

		// Extract exact last frame for seamless next-shot continuity chaining!
		lastFramePath := filepath.Join(jobDir, fmt.Sprintf("shot_%02d_lastframe.png", i))
		if extractLastFrame(ctx, shotPath, lastFramePath) == nil {
			prevLastFramePath = lastFramePath
		}

		elapsed := time.Since(shotStart).Seconds()
		m.updateJob(jobID, onProgress, func(j *Job) {
			j.ShotsDone = i + 1
			j.Shots[i].Status = "completed"
			j.Shots[i].VideoPath = shotPath
			j.Shots[i].LastFramePath = prevLastFramePath
			j.Shots[i].ElapsedSec = elapsed
			j.Percent = basePct + stepSpan
			j.Message = fmt.Sprintf("Shot %d/%d rendered (%.1fs)", i+1, len(j.Shots), elapsed)
		})
	}

	// Stage 3: Assemble final long-form movie MP4!
	finalPath := filepath.Join(jobDir, "final_movie.mp4")
	m.updateJob(jobID, onProgress, func(j *Job) {
		j.Percent = 95
		j.Message = fmt.Sprintf("Assembling %d shot(s) into final long-form MP4…", len(shotVideos))
	})

	if len(shotVideos) == 1 {
		raw, err := os.ReadFile(shotVideos[0])
		if err == nil {
			err = os.WriteFile(finalPath, raw, 0o644)
		}
		if err != nil {
			m.updateJob(jobID, onProgress, func(j *Job) {
				now := time.Now().UTC()
				j.Status = "failed"
				j.Error = "could not save final MP4: " + err.Error()
				j.Message = j.Error
				j.FinishedAt = &now
			})
			return
		}
	} else if err := concatVideosFFmpeg(ctx, shotVideos, finalPath); err != nil {
		m.updateJob(jobID, onProgress, func(j *Job) {
			now := time.Now().UTC()
			j.Status = "failed"
			j.Error = "ffmpeg final assembly failed: " + err.Error()
			j.Message = j.Error
			j.FinishedAt = &now
		})
		return
	}
	if !isMP4File(finalPath) {
		m.updateJob(jobID, onProgress, func(j *Job) {
			now := time.Now().UTC()
			j.Status = "failed"
			j.Error = "final output is missing or does not contain an MP4 container header"
			j.Message = j.Error
			j.FinishedAt = &now
		})
		return
	}

	totalDur := 0.0
	for _, s := range jSnap.Shots {
		totalDur += s.DurationSec
	}
	m.updateJob(jobID, onProgress, func(j *Job) {
		now := time.Now().UTC()
		j.FinalVideoPath = finalPath
		j.TotalDuration = totalDur
		j.Status = "completed"
		j.Percent = 100
		j.Message = fmt.Sprintf("Rendered %d-shot film (%.1fs) ready for playback & download.", len(j.Shots), totalDur)
		j.FinishedAt = &now
	})
}

func (m *Manager) findPrimaryReferenceImage(shot ShotResult) string {
	for _, cid := range shot.CharacterIDs {
		if sh, ok := m.GetSheet(cid); ok && sh.HasImage && sh.ImagePath != "" {
			return sh.ImagePath
		}
	}
	if shot.SceneID != "" {
		if sh, ok := m.GetSheet(shot.SceneID); ok && sh.HasImage && sh.ImagePath != "" {
			return sh.ImagePath
		}
	}
	return ""
}

// ==================== COMFYUI HTTP CLIENT HELPERS ====================

type comfyArtifact struct {
	Filename  string `json:"filename"`
	Subfolder string `json:"subfolder"`
	Type      string `json:"type"`
}

func (m *Manager) uploadImageToComfy(ctx context.Context, localPath, remoteName string) (string, error) {
	data, err := os.ReadFile(localPath)
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("image", remoteName)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(data); err != nil {
		return "", err
	}
	_ = mw.WriteField("overwrite", "true")
	_ = mw.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.comfyURL()+"/upload/image", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("comfyui upload failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.Name == "" {
		out.Name = remoteName
	}
	return out.Name, nil
}

func (m *Manager) executeComfyWorkflow(ctx context.Context, promptGraph map[string]any, wantKind string) (comfyArtifact, error) {
	payload, err := json.Marshal(map[string]any{
		"prompt":    promptGraph,
		"client_id": "romy-videogen",
	})
	if err != nil {
		return comfyArtifact{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.comfyURL()+"/prompt", bytes.NewReader(payload))
	if err != nil {
		return comfyArtifact{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return comfyArtifact{}, err
	}
	defer resp.Body.Close()
	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return comfyArtifact{}, fmt.Errorf("comfyui /prompt rejected (%d): %s", resp.StatusCode, strings.TrimSpace(string(rawBody)))
	}
	var queued struct {
		PromptID string `json:"prompt_id"`
		Error    any    `json:"error"`
	}
	if err := json.Unmarshal(rawBody, &queued); err != nil || queued.PromptID == "" {
		return comfyArtifact{}, fmt.Errorf("comfyui returned no prompt_id: %s", string(rawBody))
	}

	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return comfyArtifact{}, ctx.Err()
		case <-ticker.C:
			histReq, err := http.NewRequestWithContext(ctx, http.MethodGet, m.comfyURL()+"/history/"+url.PathEscape(queued.PromptID), nil)
			if err != nil {
				continue
			}
			hResp, err := m.httpClient.Do(histReq)
			if err != nil {
				continue
			}
			hRaw, _ := io.ReadAll(io.LimitReader(hResp.Body, 4<<20))
			_ = hResp.Body.Close()

			var hist map[string]struct {
				Status struct {
					StatusStr string `json:"status_str"`
					Completed bool   `json:"completed"`
				} `json:"status"`
				Outputs map[string]struct {
					Images []comfyArtifact `json:"images"`
					Gifs   []comfyArtifact `json:"gifs"`
					Videos []comfyArtifact `json:"videos"`
				} `json:"outputs"`
			}
			if json.Unmarshal(hRaw, &hist) != nil {
				continue
			}
			entry, ok := hist[queued.PromptID]
			if !ok {
				continue
			}
			if entry.Status.StatusStr == "error" {
				return comfyArtifact{}, errors.New("ComfyUI workflow execution reported an error (check ComfyUI console)")
			}
			if !entry.Status.Completed && len(entry.Outputs) == 0 {
				continue
			}
			for _, out := range entry.Outputs {
				if wantKind == "video" {
					if len(out.Gifs) > 0 {
						return out.Gifs[0], nil
					}
					if len(out.Videos) > 0 {
						return out.Videos[0], nil
					}
				} else {
					if len(out.Images) > 0 {
						return out.Images[0], nil
					}
				}
			}
			if entry.Status.Completed {
				return comfyArtifact{}, fmt.Errorf("ComfyUI completed prompt %s without a %s artifact", queued.PromptID, wantKind)
			}
		}
	}
}

func (m *Manager) downloadComfyArtifact(ctx context.Context, art comfyArtifact) ([]byte, error) {
	q := url.Values{}
	q.Set("filename", art.Filename)
	if art.Subfolder != "" {
		q.Set("subfolder", art.Subfolder)
	}
	if art.Type != "" {
		q.Set("type", art.Type)
	} else {
		q.Set("type", "output")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.comfyURL()+"/view?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("download comfy artifact %q failed: HTTP %d", art.Filename, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 512<<20))
}

func (m *Manager) interruptComfy() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.comfyURL()+"/interrupt", nil)
	if err == nil {
		if resp, err := m.httpClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}
}

// ==================== FFMPEG LAST-FRAME & CONCAT HELPERS ====================

func extractLastFrame(ctx context.Context, videoPath, outPNG string) error {
	cmd := exec.CommandContext(ctx, "ffmpeg", "-y", "-v", "error", "-sseof", "-0.12", "-i", videoPath, "-update", "1", "-frames:v", "1", outPNG)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func concatVideosFFmpeg(ctx context.Context, inputs []string, outMP4 string) error {
	if len(inputs) == 0 {
		return errors.New("no shot videos to concatenate")
	}
	listPath := outMP4 + ".concat.txt"
	var sb strings.Builder
	for _, p := range inputs {
		escaped := strings.ReplaceAll(p, "'", "'\\''")
		sb.WriteString(fmt.Sprintf("file '%s'\n", escaped))
	}
	if err := os.WriteFile(listPath, []byte(sb.String()), 0o600); err != nil {
		return err
	}
	defer os.Remove(listPath)

	// Re-encode cleanly to H.264/AAC (with faststart) so mixed silent/audio shots concatenate seamlessly!
	cmd := exec.CommandContext(ctx, "ffmpeg", "-y", "-v", "error",
		"-f", "concat", "-safe", "0", "-i", listPath,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "18", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "160k", "-movflags", "+faststart",
		outMP4,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		// Fallback video-only concat if some clips lack an audio stream
		cmd2 := exec.CommandContext(ctx, "ffmpeg", "-y", "-v", "error",
			"-f", "concat", "-safe", "0", "-i", listPath,
			"-an", "-c:v", "libx264", "-preset", "veryfast", "-crf", "18", "-pix_fmt", "yuv420p",
			"-movflags", "+faststart",
			outMP4,
		)
		if out2, err2 := cmd2.CombinedOutput(); err2 != nil {
			return fmt.Errorf("%v (%s) / fallback: %v (%s)", err, strings.TrimSpace(string(out)), err2, strings.TrimSpace(string(out2)))
		}
	}
	return nil
}
