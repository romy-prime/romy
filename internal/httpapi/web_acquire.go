package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"romy/internal/credentials"
	"romy/internal/webacquire"
)

func (s *Server) listCredentials(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"credentials": s.app.ListCredentials(),
	})
}

func (s *Server) wireguardStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"wireguard":      s.app.HostWireGuardStatus(ctx),
		"outbound_proxy": s.app.OutboundProxyStatus(ctx),
	})
}

func (s *Server) convertWireGuardSplitTunnel(w http.ResponseWriter, r *http.Request) {
	var req webacquire.SplitTunnelConvertRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.app.ConvertWireGuardSplitTunnel(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"result": res,
	})
}

func (s *Server) stageWireGuardSplitTunnelBatch(w http.ResponseWriter, r *http.Request) {
	var req webacquire.SplitTunnelBatchRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	res, err := s.app.StageWireGuardSplitTunnelBatch(ctx, req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":     true,
		"result": res,
	})
}

func (s *Server) teardownWireGuard(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Interface string `json:"interface"`
		All       bool   `json:"all"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	out, err := s.app.StageWireGuardTeardown(ctx, req.Interface, req.All)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) connectWireGuard(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Interface string `json:"interface"`
		All       bool   `json:"all"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	out, err := s.app.StageWireGuardConnect(ctx, req.Interface, req.All)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) putCredential(w http.ResponseWriter, r *http.Request) {
	var in credentials.ProfileInput
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	summary, err := s.app.PutCredential(in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":         true,
		"credential": summary,
	})
}

func (s *Server) deleteCredential(w http.ResponseWriter, r *http.Request) {
	if err := s.app.DeleteCredential(r.PathValue("id")); err != nil {
		code := http.StatusInternalServerError
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) testCredential(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	msg, err := s.app.TestCredential(ctx, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": msg,
	})
}

func (s *Server) previewWebAcquire(w http.ResponseWriter, r *http.Request) {
	var req webacquire.CrawlRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	preview, err := s.app.PreviewWebAcquire(ctx, req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"preview": preview,
	})
}

func (s *Server) startWebCrawl(w http.ResponseWriter, r *http.Request) {
	var req webacquire.CrawlRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := s.app.StartWebCrawl(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":  true,
		"job": job,
	})
}

func (s *Server) listWebCrawlJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"jobs": s.app.ListWebCrawlJobs(25),
	})
}

func (s *Server) getWebCrawlJob(w http.ResponseWriter, r *http.Request) {
	view, ok := s.app.GetWebCrawlJob(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "web crawl job not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"view": view,
	})
}

func (s *Server) cancelWebCrawlJob(w http.ResponseWriter, r *http.Request) {
	if err := s.app.CancelJob(r.PathValue("id")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Web crawl cancellation requested"})
}

func (s *Server) webBridgeStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"bridge": s.app.WebBridgeStatus(ctx),
	})
}

func (s *Server) queryWebBridge(w http.ResponseWriter, r *http.Request) {
	var req webacquire.WebBridgeRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Default to fail-closed split-tunnel WireGuard enforcement unless caller explicitly opts out.
	req.RequireTunnel = true
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	result, err := s.app.QueryWebBridge(ctx, req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"result": result,
	})
}

func (s *Server) browseResearchPage(w http.ResponseWriter, r *http.Request) {
	var req webacquire.ResearchBrowseRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	result, err := s.app.BrowseResearchPage(ctx, req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"page": result,
	})
}


func (s *Server) networkHubStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":  true,
		"hub": s.app.NetworkHubStatus(ctx),
	})
}
