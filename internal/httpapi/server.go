package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"romy/internal/app"
	"romy/internal/config"
	"romy/internal/connectors"
	"romy/internal/connectors/native"
	"romy/web"
)

type Server struct {
	app    *app.Service
	logger *slog.Logger
	mux    *http.ServeMux
}

func New(a *app.Service, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{app: a, logger: logger, mux: http.NewServeMux()}
	s.routes()
	return s.recover(s.requestLog(s.mux))
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/v1/health", s.health)
	s.mux.HandleFunc("GET /api/v1/runtime", s.runtimeStatus)
	s.mux.HandleFunc("GET /api/v1/runtime/settings", s.getRuntimeSettings)
	s.mux.HandleFunc("PUT /api/v1/runtime/settings", s.updateRuntimeSettings)
	s.mux.HandleFunc("POST /api/v1/runtime/providers", s.registerRuntime)
	s.mux.HandleFunc("DELETE /api/v1/runtime/providers/{id}", s.removeRuntime)
	s.mux.HandleFunc("POST /api/v1/runtime/providers/{id}/start", s.startRuntime)
	s.mux.HandleFunc("POST /api/v1/runtime/providers/{id}/stop", s.stopRuntime)
	s.mux.HandleFunc("GET /api/v1/system/hardware", s.hardware)
	s.mux.HandleFunc("GET /api/v1/settings/storage", s.getStorageSettings)
	s.mux.HandleFunc("PUT /api/v1/settings/storage", s.updateStorageSettings)
	s.mux.HandleFunc("GET /api/v1/settings/storage/diagnostics", s.storageDiagnostics)
	s.mux.HandleFunc("GET /api/v1/settings/model-storage", s.getModelStorage)
	s.mux.HandleFunc("PUT /api/v1/settings/model-storage", s.updateModelStorage)
	s.mux.HandleFunc("GET /api/v1/settings/model-storage/diagnostics", s.modelStorageDiagnostics)
	s.mux.HandleFunc("GET /api/v1/settings/model-storage/discovery", s.modelStoreDiscovery)
	s.mux.HandleFunc("GET /api/v1/settings/model-storage/gguf", s.listManagedGGUF)
	s.mux.HandleFunc("POST /api/v1/settings/model-storage/prepare", s.prepareModelStorage)
	s.mux.HandleFunc("DELETE /api/v1/settings/model-storage/stores/{id}", s.removeModelStore)
	s.mux.HandleFunc("GET /api/v1/connector-types", s.connectorTypes)
	s.mux.HandleFunc("GET /api/v1/connector-types/{type_id}", s.connectorType)
	s.mux.HandleFunc("GET /api/v1/connectors", s.connectors)
	s.mux.HandleFunc("GET /api/v1/connectors/discover", s.discoverConnectors)
	s.mux.HandleFunc("GET /api/v1/connectors/{id}", s.connectorInstance)
	s.mux.HandleFunc("GET /api/v1/connectors/{id}/capabilities", s.connectorCapabilities)
	s.mux.HandleFunc("POST /api/v1/connectors/{id}/health", s.checkConnectorHealth)
	s.mux.HandleFunc("POST /api/v1/connectors/{id}/inference/generate", s.generateConnectorText)
	s.mux.HandleFunc("POST /api/v1/connectors/{id}/inference/generate/stream", s.generateConnectorTextStream)
	s.mux.HandleFunc("POST /api/v1/connectors/{id}/inference/chat", s.generateConnectorChat)
	s.mux.HandleFunc("POST /api/v1/connectors/{id}/inference/chat/stream", s.generateConnectorChatStream)
	s.mux.HandleFunc("POST /api/v1/connectors/{id}/media/generate", s.generateConnectorImage)
	s.mux.HandleFunc("GET /api/v1/connectors/{id}/loras", s.listConnectorLoRAs)
	s.mux.HandleFunc("POST /api/v1/connectors/{id}/loras", s.applyConnectorLoRAs)
	s.mux.HandleFunc("GET /api/v1/pipelines", s.listPipelines)
	s.mux.HandleFunc("POST /api/v1/pipelines/execute", s.executePipeline)
	s.mux.HandleFunc("POST /api/v1/agent/run", s.runAgent)
	s.mux.HandleFunc("POST /api/v1/pipelines/execute/stream", s.executePipelineStream)
	s.mux.HandleFunc("GET /api/v1/sessions", s.listSessions)
	s.mux.HandleFunc("POST /api/v1/sessions", s.createSession)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}", s.getSession)
	s.mux.HandleFunc("PATCH /api/v1/sessions/{id}", s.updateSession)
	s.mux.HandleFunc("DELETE /api/v1/sessions/{id}", s.deleteSession)
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/messages", s.appendSessionMessages)
	s.mux.HandleFunc("GET /api/v1/memory/status", s.memoryStatus)
	s.mux.HandleFunc("GET /api/v1/memory/records", s.listMemoryRecords)
	s.mux.HandleFunc("POST /api/v1/memory/records", s.createMemoryRecord)
	s.mux.HandleFunc("GET /api/v1/memory/records/{id}", s.getMemoryRecord)
	s.mux.HandleFunc("PATCH /api/v1/memory/records/{id}", s.updateMemoryRecord)
	s.mux.HandleFunc("DELETE /api/v1/memory/records/{id}", s.deleteMemoryRecord)
	s.mux.HandleFunc("GET /api/v1/memory/media/{media_id}", s.getMemoryMedia)
	s.mux.HandleFunc("POST /api/v1/memory/recall", s.recallMemory)
	s.mux.HandleFunc("POST /api/v1/memory/consolidate", s.consolidateMemory)
	s.mux.HandleFunc("POST /api/v1/memory/lifecycle/run", s.runMemoryLifecycle)
	s.mux.HandleFunc("GET /api/v1/memory/queue", s.listCurationQueue)
	s.mux.HandleFunc("POST /api/v1/memory/queue/{id}/review", s.reviewCurationJob)
	s.mux.HandleFunc("GET /api/v1/knowledge/status", s.knowledgeStatus)
	s.mux.HandleFunc("GET /api/v1/knowledge/collections", s.listKnowledgeCollections)
	s.mux.HandleFunc("POST /api/v1/knowledge/collections", s.upsertKnowledgeCollection)
	s.mux.HandleFunc("PATCH /api/v1/knowledge/collections/{name}", s.upsertKnowledgeCollection)
	s.mux.HandleFunc("DELETE /api/v1/knowledge/collections/{name}", s.deleteKnowledgeCollection)
	s.mux.HandleFunc("GET /api/v1/knowledge/documents", s.listKnowledgeDocuments)
	s.mux.HandleFunc("GET /api/v1/knowledge/documents/{id}", s.getKnowledgeDocument)
	s.mux.HandleFunc("PATCH /api/v1/knowledge/documents/{id}", s.updateKnowledgeDocument)
	s.mux.HandleFunc("DELETE /api/v1/knowledge/documents/{id}", s.deleteKnowledgeDocument)
	s.mux.HandleFunc("POST /api/v1/knowledge/ingest", s.ingestKnowledge)
	s.mux.HandleFunc("POST /api/v1/knowledge/ingest/folder", s.ingestKnowledgeFolder)
	s.mux.HandleFunc("GET /api/v1/knowledge/intake/capabilities", s.intakeCapabilities)
	s.mux.HandleFunc("POST /api/v1/knowledge/intake/upload", s.intakeUpload)
	s.mux.HandleFunc("GET /api/v1/knowledge/intake/jobs", s.listVisionIntakeJobs)
	s.mux.HandleFunc("POST /api/v1/knowledge/documents/{id}/translate", s.translateKnowledgeDocument)
	s.mux.HandleFunc("GET /api/v1/knowledge/assets", s.listKnowledgeAssets)
	s.mux.HandleFunc("GET /api/v1/knowledge/assets/{id}", s.serveKnowledgeAsset)
	s.mux.HandleFunc("GET /api/v1/knowledge/search", s.searchKnowledge)
	s.mux.HandleFunc("POST /api/v1/knowledge/web/preview", s.previewWebAcquire)
	s.mux.HandleFunc("POST /api/v1/knowledge/web/crawl", s.startWebCrawl)
	s.mux.HandleFunc("GET /api/v1/knowledge/web/jobs", s.listWebCrawlJobs)
	s.mux.HandleFunc("GET /api/v1/knowledge/web/jobs/{id}", s.getWebCrawlJob)
	s.mux.HandleFunc("POST /api/v1/knowledge/web/jobs/{id}/cancel", s.cancelWebCrawlJob)
	s.mux.HandleFunc("GET /api/v1/web/bridge/status", s.webBridgeStatus)
	s.mux.HandleFunc("POST /api/v1/web/bridge/query", s.queryWebBridge)
	s.mux.HandleFunc("POST /api/v1/web/browser/open", s.browseResearchPage)
	s.mux.HandleFunc("GET /api/v1/speech/status", s.speechStatus)
	s.mux.HandleFunc("POST /api/v1/speech/install", s.installSpeechRuntime)
	s.mux.HandleFunc("POST /api/v1/speech/install-pro", s.installCinemaProPack)
	s.mux.HandleFunc("POST /api/v1/speech/install-lipsync", s.installLipSyncPack)
	s.mux.HandleFunc("POST /api/v1/speech/install-overlap", s.installOverlapPack)
	s.mux.HandleFunc("POST /api/v1/speech/dub", s.dubSpeechAudio)
	s.mux.HandleFunc("POST /api/v1/speech/synthesize", s.synthesizeSpeech)
	s.mux.HandleFunc("POST /api/v1/speech/speakers/reset", s.resetSpeechSpeakers)
	s.mux.HandleFunc("GET /api/v1/speech/voices", s.listSpeechVoices)
	s.mux.HandleFunc("POST /api/v1/speech/voices", s.saveSpeechVoice)
	s.mux.HandleFunc("POST /api/v1/speech/voices/save-profile", s.saveSpeechVoiceProfile)
	s.mux.HandleFunc("DELETE /api/v1/speech/voices/{slug}", s.deleteSpeechVoice)
	s.mux.HandleFunc("POST /api/v1/speech/voices/analyze-seed", s.analyzeSeedVoice)
	s.mux.HandleFunc("GET /api/v1/speech/pipewire/status", s.pipewireBridgeStatus)
	s.mux.HandleFunc("POST /api/v1/speech/pipewire/start", s.pipewireBridgeStart)
	s.mux.HandleFunc("POST /api/v1/speech/pipewire/stop", s.pipewireBridgeStop)
	s.mux.HandleFunc("GET /api/v1/speech/cinema/capabilities", s.cinemaCapabilities)
	s.mux.HandleFunc("GET /api/v1/speech/cinema/sessions", s.listCinemaSessions)
	s.mux.HandleFunc("POST /api/v1/speech/cinema/start", s.startCinemaSession)
	s.mux.HandleFunc("POST /api/v1/speech/cinema/start-upload", s.startCinemaUpload)
	s.mux.HandleFunc("GET /api/v1/speech/cinema/{id}", s.getCinemaSession)
	s.mux.HandleFunc("POST /api/v1/speech/cinema/{id}/ingest", s.ingestCinemaChunk)
	s.mux.HandleFunc("POST /api/v1/speech/cinema/{id}/finish", s.finishCinemaIngest)
	s.mux.HandleFunc("POST /api/v1/speech/cinema/{id}/render", s.renderCinemaPass2)
	s.mux.HandleFunc("POST /api/v1/speech/cinema/{id}/stop", s.stopCinemaSession)
	s.mux.HandleFunc("GET /api/v1/speech/cinema/{id}/poster", s.serveCinemaPoster)
	s.mux.HandleFunc("GET /api/v1/speech/cinema/{id}/source", s.serveCinemaSource)
	s.mux.HandleFunc("GET /api/v1/speech/cinema/{id}/segments/{file}", s.serveCinemaSegment)
	s.mux.HandleFunc("GET /api/v1/speech/cinema/{id}/download.mp4", s.downloadCinemaMP4)
	s.mux.HandleFunc("GET /api/v1/speech/cinema/{id}/playlist.m3u", s.serveCinemaPlaylist)
	s.mux.HandleFunc("GET /api/v1/restore/status", s.restoreStatus)
	s.mux.HandleFunc("POST /api/v1/restore/install", s.installRestoreRuntime)
	s.mux.HandleFunc("GET /api/v1/restore/jobs", s.listRestoreJobs)
	s.mux.HandleFunc("POST /api/v1/restore/jobs", s.startRestoreJob)
	s.mux.HandleFunc("POST /api/v1/restore/upload", s.uploadAndStartRestore)
	s.mux.HandleFunc("GET /api/v1/restore/jobs/{id}", s.getRestoreJob)
	s.mux.HandleFunc("POST /api/v1/restore/jobs/{id}/cancel", s.cancelRestoreJob)
	s.mux.HandleFunc("DELETE /api/v1/restore/jobs/{id}", s.deleteRestoreJob)
	s.mux.HandleFunc("GET /api/v1/restore/jobs/{id}/files/{index}/video", s.serveRestoreOutputVideo)
	s.mux.HandleFunc("GET /api/v1/restore/jobs/{id}/files/{index}/compare.jpg", s.serveRestoreOutputCompare)
	s.mux.HandleFunc("GET /api/v1/videogen/status", s.videogenStatus)
	s.mux.HandleFunc("GET /api/v1/videogen/sheets", s.listVideoSheets)
	s.mux.HandleFunc("POST /api/v1/videogen/sheets", s.upsertVideoSheet)
	s.mux.HandleFunc("DELETE /api/v1/videogen/sheets/{id}", s.deleteVideoSheet)
	s.mux.HandleFunc("POST /api/v1/videogen/sheets/{id}/generate-image", s.generateVideoSheetImage)
	s.mux.HandleFunc("POST /api/v1/videogen/sheets/{id}/upload-image", s.uploadVideoSheetImage)
	s.mux.HandleFunc("GET /api/v1/videogen/sheets/{id}/image", s.serveVideoSheetImage)
	s.mux.HandleFunc("POST /api/v1/videogen/storyboard/plan", s.planVideoStoryboard)
	s.mux.HandleFunc("GET /api/v1/videogen/jobs", s.listVideoGenJobs)
	s.mux.HandleFunc("POST /api/v1/videogen/jobs", s.startVideoGenJob)
	s.mux.HandleFunc("GET /api/v1/videogen/jobs/{id}", s.getVideoGenJob)
	s.mux.HandleFunc("POST /api/v1/videogen/jobs/{id}/cancel", s.cancelVideoGenJob)
	s.mux.HandleFunc("GET /api/v1/videogen/jobs/{id}/final.mp4", s.serveVideoGenFinal)
	s.mux.HandleFunc("GET /api/v1/videogen/jobs/{id}/shots/{index}/video", s.serveVideoGenShotVideo)
	s.mux.HandleFunc("GET /api/v1/coder/status", s.coderStatus)
	s.mux.HandleFunc("GET /api/v1/coder/pools", s.coderPools)
	s.mux.HandleFunc("GET /api/v1/coder/pools/smoketest", s.coderSmokeTestGet)
	s.mux.HandleFunc("POST /api/v1/coder/pools/smoketest", s.coderSmokeTestRun)
	s.mux.HandleFunc("POST /api/v1/coder/workspace", s.coderSetWorkspace)
	s.mux.HandleFunc("GET /api/v1/coder/tree", s.coderListTree)
	s.mux.HandleFunc("GET /api/v1/coder/file", s.coderReadFile)
	s.mux.HandleFunc("POST /api/v1/coder/file", s.coderWriteFile)
	s.mux.HandleFunc("GET /api/v1/coder/search", s.coderSearch)
	s.mux.HandleFunc("GET /api/v1/coder/canvas", s.coderGetCanvas)
	s.mux.HandleFunc("POST /api/v1/coder/canvas", s.coderUpdateCanvas)
	s.mux.HandleFunc("GET /api/v1/coder/git/status", s.coderGitStatus)
	s.mux.HandleFunc("GET /api/v1/coder/git/diff", s.coderGitDiff)
	s.mux.HandleFunc("GET /api/v1/coder/git/log", s.coderGitLog)
	s.mux.HandleFunc("POST /api/v1/coder/git/commit", s.coderGitCommit)
	s.mux.HandleFunc("POST /api/v1/coder/git/push", s.coderGitPush)
	s.mux.HandleFunc("POST /api/v1/coder/git/pull", s.coderGitPull)
	s.mux.HandleFunc("POST /api/v1/coder/exec", s.coderRunCommand)
	s.mux.HandleFunc("POST /api/v1/coder/approvals/{id}/approve", s.coderApprove)
	s.mux.HandleFunc("POST /api/v1/coder/approvals/{id}/reject", s.coderReject)
	s.mux.HandleFunc("POST /api/v1/coder/chat", s.coderChat)
	s.mux.HandleFunc("POST /api/v1/coder/chat/stream", s.coderChatStream)
	s.mux.HandleFunc("POST /api/v1/coder/rewrite-prompt", s.coderRewritePrompt)
	s.mux.HandleFunc("GET /api/v1/coder/messages", s.coderMessages)
	s.mux.HandleFunc("DELETE /api/v1/coder/messages", s.coderClearMessages)
	s.mux.HandleFunc("GET /api/v1/videogen/jobs/{id}/shots/{index}/keyframe", s.serveVideoGenShotKeyframe)
	s.mux.HandleFunc("GET /api/v1/credentials", s.listCredentials)
	s.mux.HandleFunc("POST /api/v1/credentials", s.putCredential)
	s.mux.HandleFunc("DELETE /api/v1/credentials/{id}", s.deleteCredential)
	s.mux.HandleFunc("POST /api/v1/credentials/{id}/test", s.testCredential)
	s.mux.HandleFunc("GET /api/v1/network/wireguard", s.wireguardStatus)
	s.mux.HandleFunc("GET /api/v1/network/hub", s.networkHubStatus)
	s.mux.HandleFunc("POST /api/v1/network/wireguard/split-tunnel-convert", s.convertWireGuardSplitTunnel)
	s.mux.HandleFunc("POST /api/v1/network/wireguard/split-tunnel-batch", s.stageWireGuardSplitTunnelBatch)
	s.mux.HandleFunc("POST /api/v1/network/wireguard/connect", s.connectWireGuard)
	s.mux.HandleFunc("POST /api/v1/network/wireguard/teardown", s.teardownWireGuard)
	s.mux.HandleFunc("GET /api/v1/providers", s.providers)
	s.mux.HandleFunc("GET /api/v1/models/catalog", s.modelCatalogue)
	s.mux.HandleFunc("GET /api/v1/arena/snapshot", s.arenaSnapshot)
	s.mux.HandleFunc("POST /api/v1/arena/runs", s.registerArenaRun)
	s.mux.HandleFunc("GET /api/v1/arena/review/status", s.arenaReviewStatus)
	s.mux.HandleFunc("POST /api/v1/arena/scorecards/import", s.importArenaScorecard)
	s.mux.HandleFunc("POST /api/v1/arena/scorecards/apply", s.applyArenaScorecard)
	s.mux.HandleFunc("POST /api/v1/router/plan", s.planRoute)
	s.mux.HandleFunc("GET /api/v1/capabilities", s.capabilities)
	s.mux.HandleFunc("GET /api/v1/backends", s.backends)
	s.mux.HandleFunc("POST /api/v1/backends", s.addBackend)
	s.mux.HandleFunc("PUT /api/v1/backends/{id}", s.updateBackend)
	s.mux.HandleFunc("DELETE /api/v1/backends/{id}", s.removeBackend)
	s.mux.HandleFunc("GET /api/v1/backends/{id}/probe", s.probeBackend)
	s.mux.HandleFunc("GET /api/v1/backends/{id}/models", s.listBackendModels)
	s.mux.HandleFunc("POST /api/v1/backends/{id}/models/install", s.installModel)
	s.mux.HandleFunc("POST /api/v1/backends/{id}/models/delete", s.deleteModel)
	s.mux.HandleFunc("GET /api/v1/models", s.allModels)
	s.mux.HandleFunc("GET /api/v1/models/assignments", s.assignments)
	s.mux.HandleFunc("PUT /api/v1/models/assignments/{capability}", s.assignModel)
	s.mux.HandleFunc("DELETE /api/v1/models/assignments/{capability}", s.clearAssignment)
	s.mux.HandleFunc("GET /api/v1/jobs", s.listJobs)
	s.mux.HandleFunc("GET /api/v1/jobs/{id}", s.getJob)
	s.mux.HandleFunc("POST /api/v1/jobs/{id}/cancel", s.cancelJob)
	s.mux.HandleFunc("GET /api/v1/catalog/ollama/search", s.searchCatalog)
	s.mux.HandleFunc("GET /api/v1/advisor/setup", s.advisorSetup)
	s.mux.HandleFunc("POST /api/v1/advisor/setup/preview", s.advisorSetupPreview)
	s.mux.HandleFunc("POST /api/v1/advisor/setup/apply", s.advisorSetupApply)
	s.mux.HandleFunc("GET /api/v1/advisor/catalog", s.advisorCatalog)
	s.mux.HandleFunc("POST /api/v1/advisor/catalog/install", s.advisorCatalogInstall)
	s.mux.HandleFunc("POST /api/v1/advisor/catalog/uninstall", s.advisorCatalogUninstall)
	s.mux.HandleFunc("GET /api/v1/advisor/review", s.advisorReview)
	s.mux.HandleFunc("POST /api/v1/advisor/review", s.advisorReview)
	s.mux.HandleFunc("GET /api/v1/advisor/matrix", s.advisorMatrix)
	s.mux.HandleFunc("POST /api/v1/advisor/recommend", s.advisorRecommend)
	s.mux.HandleFunc("GET /api/v1/ownership", s.getOwnership)
	s.mux.HandleFunc("POST /api/v1/ownership/verify", s.verifyOwnership)
	s.mux.HandleFunc("POST /api/v1/ownership/runtimes/{id}/attest", s.attestRuntimeOwnership)
	s.mux.HandleFunc("GET /api/v1/manage/imports", s.listManageImports)
	s.mux.HandleFunc("POST /api/v1/manage/imports/preview", s.previewManageImport)
	s.mux.HandleFunc("POST /api/v1/manage/imports", s.startManageImport)
	s.mux.HandleFunc("POST /api/v1/manage/imports/{id}/remove-source", s.removeImportedSource)
	s.mux.HandleFunc("POST /api/v1/manage/imports/decline", s.declineDiscoveryCandidate)
	s.mux.HandleFunc("DELETE /api/v1/manage/imports/decline/{id}", s.restoreDiscoveryCandidate)
	s.mux.HandleFunc("GET /", s.serveWebUI(http.FileServerFS(web.FS())))
}

func (s *Server) serveWebUI(files http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "endpoint not found")
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	}
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "service": "romy-core", "api_version": 1,
		"time": time.Now().UTC(), "build": currentBuildIdentity(),
	})
}

func (s *Server) runtimeStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "runtime": s.app.RuntimeSnapshot()})
}

func (s *Server) getRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": s.app.RuntimeSettings()})
}

func (s *Server) updateRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	var settings config.RuntimeSettings
	if err := decodeBody(w, r, &settings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.app.UpdateRuntimeSettings(settings); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "runtime": s.app.RuntimeSnapshot()})
}

func (s *Server) registerRuntime(w http.ResponseWriter, r *http.Request) {
	var runtime config.ProviderRuntime
	if err := decodeBody(w, r, &runtime); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.app.RegisterRuntime(runtime); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "runtime": s.app.RuntimeSnapshot()})
}

func (s *Server) removeRuntime(w http.ResponseWriter, r *http.Request) {
	if err := s.app.RemoveRuntime(r.PathValue("id")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "runtime": s.app.RuntimeSnapshot()})
}

func (s *Server) startRuntime(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 70*time.Second)
	defer cancel()
	status, err := s.app.StartRuntime(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "provider": status})
}

func (s *Server) stopRuntime(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	if err := s.app.StopRuntime(ctx, r.PathValue("id")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "runtime": s.app.RuntimeSnapshot()})
}

func (s *Server) hardware(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hardware": s.app.Hardware(ctx)})
}

func (s *Server) getStorageSettings(w http.ResponseWriter, r *http.Request) {
	storage := s.app.Storage()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"storage": storage,
		"policy": map[string]any{
			"asset_archive_optional":                                true,
			"archive_originals_are_never_cleaned_by_staging_policy": true,
			"document_intake_is_configurable":                       true,
			"path_updates_do_not_move_existing_files":               true,
		},
	})
}

func (s *Server) storageDiagnostics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"diagnostics":     s.app.StorageDiagnostics(),
		"non_destructive": true,
	})
}

func (s *Server) updateStorageSettings(w http.ResponseWriter, r *http.Request) {
	var settings config.StorageSettings
	if err := decodeBody(w, r, &settings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.app.UpdateStorage(settings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"storage": s.app.Storage(),
		"message": "Storage settings saved. Existing files were not moved or modified.",
	})
}

func (s *Server) getModelStorage(w http.ResponseWriter, r *http.Request) {
	settings := s.app.ModelStorage()
	suggestions := make(map[string]string)
	for _, provider := range s.app.ProviderInfos() {
		path, err := config.SuggestedProviderStorePath(settings.Root.Path, provider.ID)
		if err == nil {
			suggestions[provider.ID] = path
		}
	}
	for _, ct := range connectors.BuiltinRegistry().List() {
		if _, exists := suggestions[ct.ID]; exists {
			continue
		}
		if path, err := config.SuggestedProviderStorePath(settings.Root.Path, ct.ID); err == nil {
			suggestions[ct.ID] = path
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "model_storage": settings, "suggested_provider_paths": suggestions,
		"policy": map[string]any{
			"settings_are_non_destructive":                 true,
			"provider_layouts_are_native":                  true,
			"directory_creation_requires_explicit_prepare": true,
			"existing_provider_stores_are_not_moved":       true,
		},
	})
}

func (s *Server) updateModelStorage(w http.ResponseWriter, r *http.Request) {
	var settings config.ModelStorageSettings
	if err := decodeBody(w, r, &settings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.app.UpdateModelStorage(settings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "model_storage": s.app.ModelStorage(),
		"message": "Model storage settings saved. No directories or existing model files were created, moved or modified.",
	})
}

func (s *Server) modelStorageDiagnostics(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "diagnostics": s.app.ModelStorageDiagnostics(), "non_destructive": true,
	})
}

func (s *Server) modelStoreDiscovery(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"discovery": s.app.DiscoverModelStores(r.Context()),
		"read_only": true,
	})
}

func (s *Server) listManagedGGUF(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"read_only": true,
		"gguf":      s.app.ListManagedGGUFModels(),
	})
}

func (s *Server) prepareModelStorage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Approved bool `json:"approved"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !body.Approved {
		writeError(w, http.StatusBadRequest, "approved=true is required before Romy creates model-storage directories")
		return
	}
	created, err := s.app.PrepareModelStorage(true)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "created": created, "diagnostics": s.app.ModelStorageDiagnostics(),
		"message": "Configured model-storage directories are ready; existing files were not moved or deleted.",
	})
}

func (s *Server) removeModelStore(w http.ResponseWriter, r *http.Request) {
	if err := s.app.RemoveModelStore(r.PathValue("id")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Store registration removed; files on disk were not changed."})
}

func (s *Server) connectorTypes(w http.ResponseWriter, r *http.Request) {
	registry := connectors.BuiltinRegistry()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "connector_types": registry.List()})
}

func (s *Server) connectorType(w http.ResponseWriter, r *http.Request) {
	definition, ok := connectors.BuiltinRegistry().Get(r.PathValue("type_id"))
	if !ok {
		writeError(w, http.StatusNotFound, "connector type not found")
		return
	}
	writeJSON(w, http.StatusOK, definition)
}

type connectorInstanceResponse struct {
	ID              string     `json:"id"`
	TypeID          string     `json:"type_id"`
	Name            string     `json:"name"`
	Enabled         bool       `json:"enabled"`
	BaseURL         string     `json:"base_url,omitempty"`
	ExecutionTarget string     `json:"execution_target,omitempty"`
	ComputeTag      string     `json:"compute_tag,omitempty"`
	PipelineTags    []string   `json:"pipeline_tags,omitempty"`
	TagBadge        string     `json:"tag_badge,omitempty"`
	DisplayLabel    string     `json:"display_label,omitempty"`
	Ownership       string     `json:"ownership"`
	OwnershipStatus string     `json:"ownership_status,omitempty"`
	OwnershipDetail string     `json:"ownership_detail,omitempty"`
	Connectivity    string     `json:"connectivity"`
	Readiness       string     `json:"readiness,omitempty"`
	Version         string     `json:"version,omitempty"`
	CheckedAt       *time.Time `json:"checked_at,omitempty"`
}

func (s *Server) connectorInstances() []connectorInstanceResponse {
	out := make([]connectorInstanceResponse, 0)
	for _, backend := range s.app.Backends() {
		ownershipMode := "external"
		if s.app.IsManagedBackend(backend.ID) {
			ownershipMode = "managed"
		}
		baseURL := backend.BaseURL
		if parsed, err := url.Parse(baseURL); err == nil {
			parsed.User = nil
			parsed.RawQuery = ""
			parsed.Fragment = ""
			baseURL = parsed.String()
		}
		tags := s.app.ComputeBackendDisplayTags(backend)
		item := connectorInstanceResponse{
			ID: backend.ID, TypeID: backend.Provider, Name: backend.Name,
			Enabled: backend.Enabled, BaseURL: baseURL,
			ExecutionTarget: backend.ExecutionTarget,
			ComputeTag:      tags.ComputeTag,
			PipelineTags:    tags.PipelineTags,
			TagBadge:        tags.TagBadge,
			DisplayLabel:    tags.DisplayLabel,
			Ownership:       ownershipMode,
			Connectivity:    string(connectors.ConnectivityUnknown),
		}
		if rtStatus, ok := s.app.RuntimeOwnershipStatus(backend.ID); ok {
			item.OwnershipStatus = string(rtStatus.Status)
			item.OwnershipDetail = rtStatus.Detail
		}
		if obs, ok := s.app.ConnectorObservation(backend.ID); ok {
			if obs.Connectivity != "" {
				item.Connectivity = string(obs.Connectivity)
			}
			if obs.Readiness != "" && obs.Readiness != connectors.ReadinessUnknown {
				item.Readiness = string(obs.Readiness)
			}
			item.Version = obs.Version
			if !obs.CheckedAt.IsZero() {
				checkedAt := obs.CheckedAt
				item.CheckedAt = &checkedAt
			}
		}
		out = append(out, item)
	}
	return out
}

func (s *Server) connectors(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "connectors": s.connectorInstances()})
}

func (s *Server) connectorInstance(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	for _, instance := range s.connectorInstances() {
		if instance.ID == id {
			writeJSON(w, http.StatusOK, instance)
			return
		}
	}
	writeError(w, http.StatusNotFound, "connector instance not found")
}

func (s *Server) connectorCapabilities(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var instance *connectorInstanceResponse
	for _, candidate := range s.connectorInstances() {
		if candidate.ID == id {
			copy := candidate
			instance = &copy
			break
		}
	}
	if instance == nil {
		writeError(w, http.StatusNotFound, "connector instance not found")
		return
	}
	definition, ok := connectors.BuiltinRegistry().Get(instance.TypeID)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "connector_id": id, "capabilities": []any{},
			"detail": "No connector type definition is installed for this backend provider.",
		})
		return
	}
	observation, hasObservation := s.app.ConnectorObservation(id)
	capabilities := make([]map[string]any, 0, len(definition.Operations))
	for _, operation := range definition.Operations {
		declared := "supported"
		switch operation.Support {
		case connectors.SupportUnsupported:
			declared = "unsupported"
		case connectors.SupportConditional:
			declared = "conditional"
		}
		entry := map[string]any{
			"operation_id": operation.ID,
			"declared":     declared,
			"observed":     string(connectors.ObservedUnknown),
		}
		if hasObservation {
			if capObs, ok := observation.Capabilities[operation.ID]; ok {
				if capObs.State != "" {
					entry["observed"] = string(capObs.State)
				}
				if !capObs.CheckedAt.IsZero() {
					entry["checked_at"] = capObs.CheckedAt
				}
				if capObs.Evidence != "" {
					entry["evidence"] = capObs.Evidence
				}
				if capObs.Detail != "" {
					entry["detail"] = capObs.Detail
				}
			}
		}
		capabilities = append(capabilities, entry)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "connector_id": id, "capabilities": capabilities,
	})
}

func (s *Server) checkConnectorHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	observation, err := s.app.CheckConnectorHealth(ctx, r.PathValue("id"))
	if err != nil {
		status := http.StatusBadGateway
		message := strings.ToLower(err.Error())
		if strings.Contains(message, "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(message, "external") || strings.Contains(message, "disabled") {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "observation": observation})
}

func (s *Server) listConnectorLoRAs(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	adapters, err := s.app.ListConnectorLoRAs(ctx, r.PathValue("id"))
	if err != nil {
		status := http.StatusBadGateway
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(msg, "external") || strings.Contains(msg, "disabled") || strings.Contains(msg, "supported on") {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "adapters": adapters})
}

func (s *Server) applyConnectorLoRAs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Adapters []native.LoRAAdapterState `json:"adapters"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	adapters, err := s.app.ApplyConnectorLoRAs(ctx, r.PathValue("id"), req.Adapters)
	if err != nil {
		status := http.StatusBadGateway
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(msg, "external") || strings.Contains(msg, "disabled") || strings.Contains(msg, "supported on") {
			status = http.StatusConflict
		} else if strings.Contains(msg, "invalid") {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "adapters": adapters})
}

func (s *Server) discoverConnectors(w http.ResponseWriter, r *http.Request) {
	var exclude []int
	if _, portStr, err := net.SplitHostPort(r.Host); err == nil {
		if p, err := strconv.Atoi(portStr); err == nil && p > 0 {
			exclude = append(exclude, p)
		}
	}
	discovered := s.app.DiscoverLocalConnectors(connectors.DiscoverOptions{
		ExcludePorts: exclude,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"read_only":  true,
		"passive":    true,
		"discovered": discovered,
	})
}

func (s *Server) listPipelines(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	pipelines := s.app.EvaluatePipelines(ctx)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pipelines": pipelines})
}


func (s *Server) startTopicResearchFromPrompt(ctx context.Context, request app.PipelineExecuteRequest) (app.PipelineExecuteResponse, bool, error) {
	prompt := strings.TrimSpace(request.Prompt)
	if prompt == "" {
		for i := len(request.Messages) - 1; i >= 0; i-- {
			if request.Messages[i].Role == "user" && strings.TrimSpace(request.Messages[i].Content) != "" {
				prompt = request.Messages[i].Content
				break
			}
		}
	}
	topic, matched := app.ResearchTopicFromPrompt(prompt)
	if !matched {
		return app.PipelineExecuteResponse{}, false, nil
	}
	if strings.EqualFold(strings.TrimSpace(request.WebMode), "off") {
		return app.PipelineExecuteResponse{}, true, fmt.Errorf("live research was not run because web mode is off; enable WebBridge to search and crawl sources")
	}
	if err := ctx.Err(); err != nil {
		return app.PipelineExecuteResponse{}, true, err
	}

	// Conversation research must enter the same durable Think/Know/Act/Verify/Learn
	// runner as POST /agent/run. Merely queueing source crawls here left Face chat
	// with an acknowledgement while no agent ever synthesized, verified or learned.
	job, err := s.app.StartAgentJob(app.AgentRunRequest{
		Goal: prompt,
		SessionID: request.SessionID,
	})
	if err != nil {
		return app.PipelineExecuteResponse{}, true, err
	}
	statusURL := "/api/v1/jobs/" + job.ID
	message := fmt.Sprintf("Romy queued a durable Think/Know/Act/Verify/Learn research run for %q. Source discovery, polite crawls, evidence synthesis, citation verification and Learn continue in the background. Job ID: %s. Progress and the finished result are available at %s.", topic, job.ID, statusURL)
	chatMessage := connectors.ChatMessage{Role: "assistant", Content: message}
	return app.PipelineExecuteResponse{
		PipelineID:      "agent.run",
		OperationID:     "agent.run",
		BackendID:       "romy-core",
		Provider:        "romy-agent",
		Model:           "Think/Know/Act/Verify/Learn",
		SelectionMode:   "tool-execution",
		SelectionReason: "Explicit research command submitted to the durable agent runner; work continues independently of the chat request.",
		Output:          message,
		Message:         &chatMessage,
		Done:            true,
		FinishReason:    "stop",
		AgentJob:        &app.AgentJobReference{ID: job.ID, StatusURL: statusURL},
	}, true, nil
}
func (s *Server) executePipeline(w http.ResponseWriter, r *http.Request) {
	var request app.PipelineExecuteRequest
	if err := decodeBody(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(request.PipelineID) == "" {
		writeError(w, http.StatusBadRequest, "pipeline_id is required")
		return
	}
	if research, handled, researchErr := s.startTopicResearchFromPrompt(r.Context(), request); handled {
		if researchErr != nil {
			status := http.StatusBadGateway
			if strings.Contains(strings.ToLower(researchErr.Error()), "web mode is off") {
				status = http.StatusConflict
			}
			writeError(w, status, researchErr.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": research})
		return
	}
	if video, handled, videoErr := s.startVideoGenerationFromPrompt(r.Context(), request); handled {
		if videoErr != nil {
			writeError(w, http.StatusConflict, videoErr.Error())
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "result": video})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	response, err := s.app.ExecutePipeline(ctx, request)
	if err != nil {
		status := http.StatusBadGateway
		message := strings.ToLower(err.Error())
		if strings.Contains(message, "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(message, "unavailable") || strings.Contains(message, "disabled") || strings.Contains(message, "no suitable") {
			status = http.StatusConflict
		} else if strings.Contains(message, "required") || strings.Contains(message, "unsupported role") || strings.Contains(message, "must be") {
			status = http.StatusBadRequest
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": response})
}

func (s *Server) providers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "providers": s.app.ProviderInfos()})
}

func (s *Server) modelCatalogue(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	catalogue := s.app.ModelCatalogue(ctx)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "catalogue": catalogue, "summary": catalogue.Summary()})
}


func (s *Server) arenaSnapshot(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
	defer cancel()
	snapshot, err := s.app.CaptureArenaSnapshot(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "snapshot": snapshot})
}


func (s *Server) registerArenaRun(w http.ResponseWriter, r *http.Request) {
	var report app.ArenaRunReport
	if err := decodeBody(w, r, &report); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	run, err := s.app.RegisterArenaRun(ctx, report)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "run": run})
}

func (s *Server) arenaReviewStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
	defer cancel()
	status, err := s.app.ArenaReviewStatus(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "review": status})
}

func (s *Server) importArenaScorecard(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Approved  bool              `json:"approved"`
		Scorecard app.ArenaScorecard `json:"scorecard"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
	defer cancel()
	card, err := s.app.ImportArenaScorecard(ctx, body.Scorecard, body.Approved)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "scorecard": card})
}

func (s *Server) applyArenaScorecard(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Approved     bool              `json:"approved"`
		ScorecardID  string            `json:"scorecard_id"`
		Assignments  map[string]string `json:"assignments"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	assignments, err := s.app.ApplyArenaScorecard(ctx, body.ScorecardID, body.Assignments, body.Approved)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "assignments": assignments})
}

func (s *Server) planRoute(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Task string `json:"task"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 100*time.Second)
	defer cancel()
	plan, err := s.app.PlanTask(ctx, body.Task)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "plan": plan, "execution_started": false})
}

func (s *Server) capabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "capabilities": s.app.Capabilities()})
}

type backendResponse struct {
	config.Backend
	ComputeTag   string   `json:"compute_tag,omitempty"`
	PipelineTags []string `json:"pipeline_tags,omitempty"`
	TagBadge     string   `json:"tag_badge,omitempty"`
	DisplayLabel string   `json:"display_label,omitempty"`
}

func (s *Server) backends(w http.ResponseWriter, r *http.Request) {
	raw := s.app.Backends()
	enriched := make([]backendResponse, 0, len(raw))
	for _, b := range raw {
		tags := s.app.ComputeBackendDisplayTags(b)
		enriched = append(enriched, backendResponse{
			Backend:      b,
			ComputeTag:   tags.ComputeTag,
			PipelineTags: tags.PipelineTags,
			TagBadge:     tags.TagBadge,
			DisplayLabel: tags.DisplayLabel,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backends": enriched})
}

func (s *Server) addBackend(w http.ResponseWriter, r *http.Request) {
	var b config.Backend
	if err := decodeBody(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.app.AddBackend(b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "backend": b})
}

func (s *Server) updateBackend(w http.ResponseWriter, r *http.Request) {
	var b config.Backend
	if err := decodeBody(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.app.UpdateBackend(r.PathValue("id"), b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, _ := s.app.GetBackend(r.PathValue("id"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backend": updated})
}

func (s *Server) removeBackend(w http.ResponseWriter, r *http.Request) {
	if err := s.app.RemoveBackend(r.PathValue("id")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) probeBackend(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.app.GetBackend(id); !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("backend %q not found", id))
		return
	}
	if !s.app.IsManagedBackend(id) {
		writeError(w, http.StatusConflict, "external services are not probed or managed by Romy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	out, err := s.app.ProbeBackend(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	status := http.StatusOK
	if !out.Reachable {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, map[string]any{"ok": out.Reachable, "probe": out})
}

func (s *Server) listBackendModels(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.app.GetBackend(id); !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("backend %q not found", id))
		return
	}
	if !s.app.IsManagedBackend(id) {
		writeError(w, http.StatusConflict, "external service model inventory is not queried by Romy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	models, err := s.app.ListModels(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backend_id": r.PathValue("id"), "models": models, "storage_policy": "The selected provider adapter controls installation and native model storage"})
}

func (s *Server) installModel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model    string `json:"model"`
		Approved bool   `json:"approved"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !body.Approved {
		writeError(w, http.StatusBadRequest, "approved=true is required; downloads must be explicitly approved by the user")
		return
	}
	job, err := s.app.InstallModel(r.PathValue("id"), body.Model, body.Approved)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok": true, "job": job,
		"storage": "Romy coordinates mutations by configured physical provider store. The selected provider owns the native file layout; Romy serializes writes and verifies every configured endpoint consuming that store.",
	})
}

func (s *Server) deleteModel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model    string `json:"model"`
		Approved bool   `json:"approved"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.app.DeleteModelContext(r.Context(), r.PathValue("id"), body.Model, body.Approved); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_model": body.Model})
}

func (s *Server) allModels(w http.ResponseWriter, r *http.Request) {
	type result struct {
		Backend config.Backend `json:"backend"`
		Models  any            `json:"models,omitempty"`
		Error   string         `json:"error,omitempty"`
	}
	results := make([]result, 0)
	for _, b := range s.app.Backends() {
		if !s.app.IsManagedBackend(b.ID) {
			continue
		}
		entry := result{Backend: b}
		if !b.Enabled {
			entry.Error = "backend disabled"
			results = append(results, entry)
			continue
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		models, err := s.app.ListModels(ctx, b.ID)
		cancel()
		if err != nil {
			if s.app.IsManagedRuntimeStopped(b.ID) {
				entry.Models = []any{}
			} else {
				entry.Error = err.Error()
			}
		} else {
			entry.Models = models
		}
		results = append(results, entry)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backends": results})
}

func (s *Server) assignments(w http.ResponseWriter, r *http.Request) {
	cfg := s.app.Config.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "assignments": cfg.Assignments, "capabilities": s.app.Capabilities()})
}

func (s *Server) assignModel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BackendID string `json:"backend_id"`
		Model     string `json:"model"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	capID := r.PathValue("capability")
	if err := s.app.Assign(capID, body.BackendID, body.Model); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	assignment := s.app.Config.Snapshot().Assignments[capID]
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "capability": capID, "assignment": assignment})
}

func (s *Server) clearAssignment(w http.ResponseWriter, r *http.Request) {
	capID := r.PathValue("capability")
	if err := s.app.ClearAssignment(capID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "capability": capID})
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 500 {
		limit = 500
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "jobs": s.app.Jobs.List(r.URL.Query().Get("status"), limit)})
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	j, ok := s.app.Jobs.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "job not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job": j})
}

func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.app.CancelJob(id); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	job, _ := s.app.Jobs.Get(id)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "job": job})
}

func (s *Server) searchCatalog(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	results, err := s.app.SearchCatalog(ctx, r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "source": "Ollama Library website (HTML catalog adapter)", "results": results})
}

func decodeBody(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1024*1024)
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("request body is required")
		}
		return err
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		return errors.New("request body must contain one JSON object")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": message})
}

func (s *Server) requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		s.logger.Info("http request", "method", r.Method, "path", r.URL.Path, "duration_ms", time.Since(start).Milliseconds())
	})
}
func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("request panic", "panic", recovered, "path", r.URL.Path)
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

var _ = strings.TrimSpace

func (s *Server) generateConnectorText(w http.ResponseWriter, r *http.Request) {
	var request connectors.GenerateRequest
	if err := decodeBody(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := request.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Minute)
	defer cancel()
	response, err := s.app.GenerateText(ctx, r.PathValue("id"), request)
	if err != nil {
		status := http.StatusBadGateway
		message := strings.ToLower(err.Error())
		if strings.Contains(message, "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(message, "external") || strings.Contains(message, "disabled") {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": response})
}

func (s *Server) generateConnectorChat(w http.ResponseWriter, r *http.Request) {
	var request connectors.ChatRequest
	if err := decodeBody(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := request.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Minute)
	defer cancel()
	response, err := s.app.GenerateChat(ctx, r.PathValue("id"), request)
	if err != nil {
		status := http.StatusBadGateway
		message := strings.ToLower(err.Error())
		if strings.Contains(message, "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(message, "external") || strings.Contains(message, "disabled") {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": response})
}

func (s *Server) generateConnectorImage(w http.ResponseWriter, r *http.Request) {
	var request connectors.ImageGenerateRequest
	if err := decodeBody(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := request.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	response, err := s.app.GenerateImage(ctx, r.PathValue("id"), request)
	if err != nil {
		writeConnectorErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": response})
}

func (s *Server) generateConnectorTextStream(w http.ResponseWriter, r *http.Request) {
	var request connectors.GenerateRequest
	if err := decodeBody(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := request.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	if err := s.preflightManagedConnector(id); err != nil {
		writeConnectorErr(w, err)
		return
	}

	flusher, ok := prepareSSE(w)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported by HTTP writer")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()

	if err := s.app.GenerateTextStream(ctx, id, request, func(ev connectors.StreamEvent) error {
		return writeSSE(w, flusher, ev.Event, ev)
	}); err != nil && ctx.Err() == nil {
		_ = writeSSE(w, flusher, "error", map[string]string{"error": err.Error()})
	}
}

func (s *Server) generateConnectorChatStream(w http.ResponseWriter, r *http.Request) {
	var request connectors.ChatRequest
	if err := decodeBody(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := request.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	if err := s.preflightManagedConnector(id); err != nil {
		writeConnectorErr(w, err)
		return
	}

	flusher, ok := prepareSSE(w)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported by HTTP writer")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()

	if err := s.app.GenerateChatStream(ctx, id, request, func(ev connectors.StreamEvent) error {
		return writeSSE(w, flusher, ev.Event, ev)
	}); err != nil && ctx.Err() == nil {
		_ = writeSSE(w, flusher, "error", map[string]string{"error": err.Error()})
	}
}

func (s *Server) executePipelineStream(w http.ResponseWriter, r *http.Request) {
	var request app.PipelineExecuteRequest
	if err := decodeBody(w, r, &request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(request.PipelineID) == "" {
		writeError(w, http.StatusBadRequest, "pipeline_id is required")
		return
	}
	if research, handled, researchErr := s.startTopicResearchFromPrompt(r.Context(), request); handled {
		if researchErr != nil {
			status := http.StatusBadGateway
			if strings.Contains(strings.ToLower(researchErr.Error()), "web mode is off") {
				status = http.StatusConflict
			}
			writeError(w, status, researchErr.Error())
			return
		}
		flusher, ok := prepareSSE(w)
		if !ok {
			writeError(w, http.StatusInternalServerError, "streaming is not supported by HTTP writer")
			return
		}
		selection := app.PipelineSelection{
			PipelineID:      research.PipelineID,
			OperationID:     research.OperationID,
			BackendID:       research.BackendID,
			Provider:        research.Provider,
			Model:           research.Model,
			SelectionMode:   research.SelectionMode,
			SelectionReason: research.SelectionReason,
		}
		if err := writeSSE(w, flusher, "selected", selection); err != nil {
			return
		}
		if err := writeSSE(w, flusher, "delta", map[string]string{"delta": research.Output}); err != nil {
			return
		}
		_ = writeSSE(w, flusher, "done", research)
		return
	}
	if video, handled, videoErr := s.startVideoGenerationFromPrompt(r.Context(), request); handled {
		if videoErr != nil {
			writeError(w, http.StatusConflict, videoErr.Error())
			return
		}
		flusher, ok := prepareSSE(w)
		if !ok {
			writeError(w, http.StatusInternalServerError, "streaming is not supported by HTTP writer")
			return
		}
		selection := app.PipelineSelection{
			PipelineID:      video.PipelineID,
			OperationID:     video.OperationID,
			BackendID:       video.BackendID,
			Provider:        video.Provider,
			Model:           video.Model,
			SelectionMode:   video.SelectionMode,
			SelectionReason: video.SelectionReason,
		}
		if err := writeSSE(w, flusher, "selected", selection); err != nil {
			return
		}
		if err := writeSSE(w, flusher, "delta", map[string]string{"delta": video.Output}); err != nil {
			return
		}
		_ = writeSSE(w, flusher, "done", video)
		return
	}

	prepCtx, prepCancel := context.WithTimeout(r.Context(), 40*time.Second)
	selection, startStream, err := s.app.PreparePipelineStream(prepCtx, request)
	prepCancel()
	if err != nil {
		writeConnectorErr(w, err)
		return
	}

	flusher, ok := prepareSSE(w)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming is not supported by HTTP writer")
		return
	}
	if err := writeSSE(w, flusher, "selected", selection); err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	if err := startStream(ctx, func(ev connectors.StreamEvent) error {
		return writeSSE(w, flusher, ev.Event, ev)
	}); err != nil && ctx.Err() == nil {
		_ = writeSSE(w, flusher, "error", map[string]string{"error": err.Error()})
	}
}

func (s *Server) preflightManagedConnector(id string) error {
	backend, ok := s.app.GetBackend(id)
	if !ok {
		return fmt.Errorf("connector instance %q not found", id)
	}
	if !backend.Enabled {
		return fmt.Errorf("connector instance %q is disabled", id)
	}
	if !s.app.IsManagedBackend(id) {
		return fmt.Errorf("backend %q is external; Romy leaves its service and workflows under its owner's control", id)
	}
	return nil
}

func writeConnectorErr(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "not found") {
		status = http.StatusNotFound
	} else if strings.Contains(message, "external") || strings.Contains(message, "disabled") || strings.Contains(message, "unavailable") || strings.Contains(message, "no suitable") {
		status = http.StatusConflict
	} else if strings.Contains(message, "required") || strings.Contains(message, "unsupported role") || strings.Contains(message, "must be") {
		status = http.StatusBadRequest
	}
	writeError(w, status, err.Error())
}

func prepareSSE(w http.ResponseWriter) (http.Flusher, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	return flusher, true
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, eventName string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if eventName == "" {
		eventName = "message"
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventName, data); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}
