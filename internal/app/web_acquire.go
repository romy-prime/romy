package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"romy/internal/credentials"
	"romy/internal/jobs"
	"romy/internal/memory"
	"romy/internal/webacquire"
)

var managedWGIfaceRe = regexp.MustCompile(`^romy-wg[0-9]{1,2}package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"romy/internal/credentials"
	"romy/internal/jobs"
	"romy/internal/memory"
	"romy/internal/webacquire"
)

)

const maxConcurrentWebCrawls = 4

// WebCrawlJobView combines Romy's durable Job metadata with live acquisition
// progress and the transparent URL audit log.
type WebCrawlJobView struct {
	Job      jobs.Job                  `json:"job"`
	Progress *webacquire.CrawlProgress `json:"progress,omitempty"`
}

func (s *Service) ListCredentials() []credentials.ProfileSummary {
	if s == nil || s.Credentials == nil {
		return []credentials.ProfileSummary{}
	}
	return s.Credentials.List()
}

func (s *Service) PutCredential(in credentials.ProfileInput) (credentials.ProfileSummary, error) {
	if s == nil || s.Credentials == nil {
		return credentials.ProfileSummary{}, errors.New("credential store is not initialized")
	}
	return s.Credentials.Put(in)
}

func (s *Service) DeleteCredential(id string) error {
	if s == nil || s.Credentials == nil {
		return errors.New("credential store is not initialized")
	}
	return s.Credentials.Delete(id)
}

func (s *Service) TestCredential(ctx context.Context, id string) (string, error) {
	if s == nil || s.Credentials == nil {
		return "", errors.New("credential store is not initialized")
	}
	prof, ok := s.Credentials.Resolve(id)
	if !ok {
		return "", fmt.Errorf("credential profile %q not found", id)
	}
	return webacquire.TestProxyProfile(ctx, &prof)
}

func (s *Service) wireguardStagingDir() string {
	if s == nil || strings.TrimSpace(s.stateDir) == "" {
		return ""
	}
	return filepath.Join(s.stateDir, "wireguard-staging")
}

func (s *Service) HostWireGuardStatus(ctx context.Context) webacquire.HostWireGuardStatus {
	st := webacquire.DetectHostWireGuard(ctx)
	if dir := s.wireguardStagingDir(); dir != "" {
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					st.PendingStaged++
				}
			}
		}
		statusPath := filepath.Join(s.stateDir, "wireguard-sync-status.json")
		if raw, err := os.ReadFile(statusPath); err == nil {
			var receipt struct {
				Message string   `json:"message"`
				Errors  []string `json:"errors"`
			}
			if json.Unmarshal(raw, &receipt) == nil && receipt.Message != "" {
				st.LastSyncNote = receipt.Message
				if len(receipt.Errors) > 0 {
					st.LastSyncNote += " · " + receipt.Errors[0]
				}
			}
		}
	}
	return st
}

// ConvertWireGuardSplitTunnel transforms a standard hide.me / WireGuard .conf
// into a strict Romy-only split-tunnel-always wg-quick config strictly in memory
// (never persisting or logging the private key).
func (s *Service) ConvertWireGuardSplitTunnel(req webacquire.SplitTunnelConvertRequest) (webacquire.SplitTunnelConvertResult, error) {
	return webacquire.ConvertToRomySplitTunnelConfig(req)
}

// StageWireGuardSplitTunnelBatch converts 1..16 dropped provider WireGuard .conf
// files into strict Romy-only split-tunnel configs, saves each route + extracted
// tunnel DNS into Romy's route store, and stages the .conf files into
// <stateDir>/wireguard-staging/ (0700/0600) for automatic activation by
// romy-wg-sync.path (or manual `sudo romy-provision wg-sync`).
func (s *Service) StageWireGuardSplitTunnelBatch(ctx context.Context, req webacquire.SplitTunnelBatchRequest) (webacquire.SplitTunnelBatchResult, error) {
	if len(req.Files) == 0 {
		return webacquire.SplitTunnelBatchResult{}, errors.New("at least one WireGuard .conf file is required")
	}
	if len(req.Files) > 16 {
		return webacquire.SplitTunnelBatchResult{}, errors.New("maximum 16 WireGuard configs per batch")
	}
	stagingDir := s.wireguardStagingDir()
	if stagingDir == "" {
		return webacquire.SplitTunnelBatchResult{}, errors.New("Romy Core state directory is not configured for staging")
	}
	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		return webacquire.SplitTunnelBatchResult{}, fmt.Errorf("create WireGuard staging dir: %w", err)
	}

	taken := map[string]bool{}
	if !req.ReplaceExisting {
		st := webacquire.DetectHostWireGuard(ctx)
		for _, iface := range st.Interfaces {
			taken[iface.Name] = true
		}
		if s.Credentials != nil {
			for _, p := range s.Credentials.List() {
				if p.Kind == credentials.KindWireGuardIface && p.Endpoint != "" {
					taken[p.Endpoint] = true
				}
			}
		}
	}

	nextIdx := req.StartIndex
	if nextIdx < 0 || req.ReplaceExisting {
		nextIdx = 0
	}
	allocIface := func() (string, error) {
		for nextIdx < 32 {
			cand := fmt.Sprintf("romy-wg%d", nextIdx)
			nextIdx++
			if !taken[cand] {
				taken[cand] = true
				return cand, nil
			}
		}
		return "", errors.New("no free romy-wgN interface slot available (enable Replace Existing to reset from romy-wg0)")
	}

	type prepared struct {
		entry webacquire.SplitTunnelBatchEntry
		text  string
	}
	items := make([]prepared, 0, len(req.Files))
	for i, f := range req.Files {
		ifaceName, err := allocIface()
		if err != nil {
			return webacquire.SplitTunnelBatchResult{}, err
		}
		conv, err := webacquire.ConvertToRomySplitTunnelConfig(webacquire.SplitTunnelConvertRequest{
			RawConfig:     f.RawConfig,
			InterfaceName: ifaceName,
		})
		if err != nil {
			label := strings.TrimSpace(f.Filename)
			if label == "" {
				label = fmt.Sprintf("file #%d", i+1)
			}
			return webacquire.SplitTunnelBatchResult{}, fmt.Errorf("%s: %w", label, err)
		}
		if err := webacquire.ValidateSplitTunnelConfig(conv.ConfigText); err != nil {
			return webacquire.SplitTunnelBatchResult{}, err
		}
		profName := webacquire.FriendlyRouteName(f.Filename, conv.Endpoint, conv.InterfaceName)
		items = append(items, prepared{
			entry: webacquire.SplitTunnelBatchEntry{
				SourceFilename: strings.TrimSpace(f.Filename),
				ProfileName:    profName,
				InterfaceName:  conv.InterfaceName,
				RoutingTable:   conv.RoutingTable,
				Addresses:      conv.Addresses,
				PrimaryDNS:     conv.PrimaryDNS,
				Endpoint:       conv.Endpoint,
			},
			text: conv.ConfigText,
		})
	}

	// If replacing existing layout, clear previously saved managed romy-wg* routes first.
	if req.ReplaceExisting && s.Credentials != nil {
		for _, p := range s.Credentials.List() {
			if p.Kind == credentials.KindWireGuardIface && managedWGIfaceRe.MatchString(p.Endpoint) {
				_ = s.Credentials.Delete(p.ID)
			}
		}
		// Clear any stale staging entries so the new batch is atomic.
		if oldEntries, err := os.ReadDir(stagingDir); err == nil {
			for _, e := range oldEntries {
				if !e.IsDir() {
					_ = os.Remove(filepath.Join(stagingDir, e.Name()))
				}
			}
		}
		if err := os.WriteFile(filepath.Join(stagingDir, "replace.flag"), []byte("1\n"), 0o600); err != nil {
			return webacquire.SplitTunnelBatchResult{}, fmt.Errorf("write replace marker: %w", err)
		}
	}

	outEntries := make([]webacquire.SplitTunnelBatchEntry, 0, len(items))
	for _, item := range items {
		target := filepath.Join(stagingDir, item.entry.InterfaceName+".conf")
		if err := os.WriteFile(target, []byte(item.text), 0o600); err != nil {
			return webacquire.SplitTunnelBatchResult{}, fmt.Errorf("stage %s: %w", item.entry.InterfaceName, err)
		}
		if s.Credentials != nil {
			_, _ = s.Credentials.Put(credentials.ProfileInput{
				ID:        item.entry.InterfaceName,
				Name:      item.entry.ProfileName,
				Provider:  "hide.me",
				Kind:      credentials.KindWireGuardIface,
				Endpoint:  item.entry.InterfaceName,
				TunnelDNS: item.entry.PrimaryDNS,
				Notes:     fmt.Sprintf("Split-tunnel table %d · %s", item.entry.RoutingTable, item.entry.Endpoint),
			})
		}
		outEntries = append(outEntries, item.entry)
	}

	st := s.HostWireGuardStatus(ctx)
	return webacquire.SplitTunnelBatchResult{
		Entries:         outEntries,
		StagedDir:       stagingDir,
		ReplaceExisting: req.ReplaceExisting,
		AutoSyncActive:  st.AutoSyncActive,
		ActivateCommand: "sudo romy-provision wg-sync",
		EnableAutoCmds: []string{
			"sudo systemctl daemon-reload && sudo systemctl enable --now romy-wg-sync.path",
		},
	}, nil
}

// StageWireGuardTeardown stages clean teardown of one managed romy-wgN interface
// (or all romy-wg* interfaces when all == true) and removes matching saved routes.
func (s *Service) StageWireGuardTeardown(ctx context.Context, iface string, all bool) (map[string]any, error) {
	stagingDir := s.wireguardStagingDir()
	if stagingDir == "" {
		return nil, errors.New("Romy Core state directory is not configured for staging")
	}
	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		return nil, fmt.Errorf("create WireGuard staging dir: %w", err)
	}
	if all {
		if s.Credentials != nil {
			for _, p := range s.Credentials.List() {
				if p.Kind == credentials.KindWireGuardIface && managedWGIfaceRe.MatchString(p.Endpoint) {
					_ = s.Credentials.Delete(p.ID)
				}
			}
		}
		if err := os.WriteFile(filepath.Join(stagingDir, "remove-all.req"), []byte("1\n"), 0o600); err != nil {
			return nil, fmt.Errorf("stage remove-all request: %w", err)
		}
	} else {
		iface = strings.TrimSpace(iface)
		if !managedWGIfaceRe.MatchString(iface) {
			return nil, fmt.Errorf("can only tear down Romy-managed romy-wgN interfaces, got %q", iface)
		}
		if s.Credentials != nil {
			for _, p := range s.Credentials.List() {
				if p.Kind == credentials.KindWireGuardIface && p.Endpoint == iface {
					_ = s.Credentials.Delete(p.ID)
				}
			}
		}
		if err := os.WriteFile(filepath.Join(stagingDir, "remove-"+iface+".req"), []byte("1\n"), 0o600); err != nil {
			return nil, fmt.Errorf("stage teardown for %s: %w", iface, err)
		}
	}
	st := s.HostWireGuardStatus(ctx)
	return map[string]any{
		"ok":               true,
		"auto_sync_active": st.AutoSyncActive,
		"activate_command": "sudo romy-provision wg-sync",
		"message": func() string {
			if st.AutoSyncActive {
				return "Teardown staged — romy-wg-sync.path will bring down and clean up automatically in a moment."
			}
			return "Teardown staged — run `sudo romy-provision wg-sync` (or enable romy-wg-sync.path for automatic teardown)."
		}(),
	}, nil
}

// StageWireGuardConnect stages a connect/reconnect request for one existing
// managed /etc/wireguard/romy-wgN.conf interface (or all installed romy-wg*
// interfaces when all == true) without removing or re-importing any configs.
func (s *Service) StageWireGuardConnect(ctx context.Context, iface string, all bool) (map[string]any, error) {
	stagingDir := s.wireguardStagingDir()
	if stagingDir == "" {
		return nil, errors.New("Romy Core state directory is not configured for staging")
	}
	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		return nil, fmt.Errorf("create WireGuard staging dir: %w", err)
	}
	targetLabel := "all installed romy-wg* routes"
	if all {
		if err := os.WriteFile(filepath.Join(stagingDir, "connect-all.req"), []byte("1\n"), 0o600); err != nil {
			return nil, fmt.Errorf("stage connect-all request: %w", err)
		}
	} else {
		iface = strings.TrimSpace(iface)
		if !managedWGIfaceRe.MatchString(iface) {
			return nil, fmt.Errorf("can only connect Romy-managed romy-wgN interfaces, got %q", iface)
		}
		targetLabel = iface
		if err := os.WriteFile(filepath.Join(stagingDir, "connect-"+iface+".req"), []byte("1\n"), 0o600); err != nil {
			return nil, fmt.Errorf("stage connect for %s: %w", iface, err)
		}
	}
	st := s.HostWireGuardStatus(ctx)
	return map[string]any{
		"ok":               true,
		"auto_sync_active": st.AutoSyncActive,
		"activate_command": "sudo romy-provision wg-sync",
		"message": func() string {
			if st.AutoSyncActive {
				return fmt.Sprintf("Connect staged for %s — romy-wg-sync.path is bringing tunnels UP now.", targetLabel)
			}
			return fmt.Sprintf("Connect staged for %s — run `sudo romy-provision wg-sync` (or enable romy-wg-sync.path for automatic activation).", targetLabel)
		}(),
	}, nil
}

func (s *Service) resolveWebRoute(req webacquire.CrawlRequest) (*credentials.ResolvedProfile, error) {
	if iface := strings.TrimSpace(req.WireGuardIface); iface != "" {
		return &credentials.ResolvedProfile{
			ProfileSummary: credentials.ProfileSummary{
				ID:       "wg-live:" + iface,
				Name:     "WireGuard " + iface,
				Provider: "host-wireguard",
				Kind:     credentials.KindWireGuardIface,
				Endpoint: iface,
			},
		}, nil
	}
	id := strings.TrimSpace(req.CredentialID)
	if id == "" && webacquire.IsLocalOrLANURL(req.SeedURL) {
		return nil, nil
	}
	if id == "" || id == "wg-pool:auto" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		st := webacquire.DetectHostWireGuard(ctx)
		savedDNS := map[string]string{}
		if s.Credentials != nil {
			for _, p := range s.Credentials.List() {
				if p.Kind == credentials.KindWireGuardIface && p.Endpoint != "" && p.TunnelDNS != "" {
					savedDNS[p.Endpoint] = p.TunnelDNS
				}
			}
		}
		var ifaces []string
		var dnsList []string
		for _, item := range st.Interfaces {
			if webacquire.IsManagedOutboundWireGuard(item.Name) && item.IsWireGuard &&
				item.Up && !item.IsDefaultRoute && len(item.Addresses) > 0 {
				ifaces = append(ifaces, item.Name)
				dnsList = append(dnsList, savedDNS[item.Name])
			}
		}
		if len(ifaces) == 0 {
			return nil, errors.New("no active split-tunnel WireGuard interfaces detected — refusing to leak traffic directly")
		}
		return &credentials.ResolvedProfile{
			ProfileSummary: credentials.ProfileSummary{
				ID:        "wg-pool:auto",
				Name:      fmt.Sprintf("Split-Tunnel Pool (%d routes)", len(ifaces)),
				Provider:  "host-wireguard-pool",
				Kind:      credentials.KindWireGuardIface,
				Endpoint:  strings.Join(ifaces, ","),
				TunnelDNS: strings.Join(dnsList, ","),
			},
		}, nil
	}
	if strings.HasPrefix(id, "wg-live:") {
		iface := strings.TrimSpace(strings.TrimPrefix(id, "wg-live:"))
		if iface == "" {
			return nil, errors.New("WireGuard interface name is empty")
		}
		tunnelDNS := ""
		if s.Credentials != nil {
			for _, p := range s.Credentials.List() {
				if p.Kind == credentials.KindWireGuardIface && p.Endpoint == iface && p.TunnelDNS != "" {
					tunnelDNS = p.TunnelDNS
					break
				}
			}
		}
		return &credentials.ResolvedProfile{
			ProfileSummary: credentials.ProfileSummary{
				ID:        id,
				Name:      "WireGuard " + iface,
				Provider:  "host-wireguard",
				Kind:      credentials.KindWireGuardIface,
				Endpoint:  iface,
				TunnelDNS: tunnelDNS,
			},
		}, nil
	}
	if id == "" {
		return nil, nil
	}
	if s.Credentials == nil {
		return nil, errors.New("credential store is not initialized")
	}
	prof, ok := s.Credentials.Resolve(id)
	if !ok {
		return nil, fmt.Errorf("credential profile %q not found", id)
	}
	return &prof, nil
}

// PreviewWebAcquire checks robots.txt, scope, and sample links BEFORE starting a crawl.
func (s *Service) PreviewWebAcquire(ctx context.Context, req webacquire.CrawlRequest) (webacquire.PreviewResult, error) {
	prof, err := s.resolveWebRoute(req)
	if err != nil {
		return webacquire.PreviewResult{}, err
	}
	return webacquire.Preview(ctx, req, prof)
}

// StartWebCrawl launches a polite, variable-paced, cancellable background job
// that absorbs pages within scope into the selected Topic Knowledge Base.
func (s *Service) StartWebCrawl(req webacquire.CrawlRequest) (jobs.Job, error) {
	if s == nil || s.Jobs == nil {
		return jobs.Job{}, errors.New("Romy Core job manager is not initialized")
	}
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return jobs.Job{}, errors.New("knowledge subsystem is not initialized")
	}
	normReq, seedURL, err := webacquire.Normalize(req)
	if err != nil {
		return jobs.Job{}, err
	}
	prof, err := s.resolveWebRoute(normReq)
	if err != nil {
		return jobs.Job{}, err
	}

	col := strings.TrimSpace(normReq.Collection)
	if col == "" {
		col = seedURL.Host
	}
	createdCol, cErr := eng.Know().UpsertCollection(memory.KnowledgeCollectionInput{
		Name:        col,
		DisplayName: col,
	})
	if cErr == nil && createdCol.Name != "" {
		col = createdCol.Name
	}

	transportDesc := "direct"
	if prof != nil {
		transportDesc = fmt.Sprintf("%s (%s)", prof.Name, prof.Provider)
	}
	job, err := s.Jobs.Create(jobs.Job{
		Type:    "knowledge.crawl",
		Name:    fmt.Sprintf("Absorb %s -> %s", seedURL.Host, col),
		Model:   col,
		Status:  "queued",
		Message: fmt.Sprintf("Preparing polite crawl (%s, max %d pages, %d–%dms jitter) via %s", normReq.Scope, normReq.MaxPages, normReq.MinDelayMS, normReq.MaxDelayMS, transportDesc),
	})
	if err != nil {
		return jobs.Job{}, err
	}

	slots := s.webCrawlSlots
	if slots == nil {
		s.pullsMu.Lock()
		if s.webCrawlSlots == nil {
			s.webCrawlSlots = make(chan struct{}, maxConcurrentWebCrawls)
		}
		slots = s.webCrawlSlots
		s.pullsMu.Unlock()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	s.pullsMu.Lock()
	if s.pullCancels == nil {
		s.pullCancels = make(map[string]context.CancelFunc)
	}
	s.pullCancels[job.ID] = cancel
	s.pullsMu.Unlock()

	go func() {
		defer func() {
			cancel()
			s.pullsMu.Lock()
			delete(s.pullCancels, job.ID)
			s.pullsMu.Unlock()
		}()

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Message = fmt.Sprintf("Queued for one of %d concurrent web absorption slots", maxConcurrentWebCrawls)
		})

		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				if errors.Is(ctx.Err(), context.Canceled) {
					j.Status = "cancelled"
					j.Message = "Web absorption cancelled while queued"
				} else {
					j.Status = "failed"
					j.Error = ctx.Err().Error()
					j.Message = "Web absorption expired while waiting for a worker slot"
				}
				j.FinishedAt = time.Now().UTC()
			})
			return
		}
		if ctx.Err() != nil {
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Status = "cancelled"
				j.Message = "Web absorption cancelled before crawling began"
				j.FinishedAt = time.Now().UTC()
			})
			return
		}
		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "running"
			j.StartedAt = time.Now().UTC()
			j.Message = "Started polite absorption"
		})

		saveProgress := func(p webacquire.CrawlProgress) {
			s.webCrawlMu.Lock()
			if s.webCrawlLogs == nil {
				s.webCrawlLogs = map[string]webacquire.CrawlProgress{}
			}
			cp := p
			cp.Log = append([]webacquire.AcquisitionLogEntry(nil), p.Log...)
			s.webCrawlLogs[job.ID] = cp
			s.webCrawlMu.Unlock()

			pct := 0.0
			if p.MaxPages > 0 {
				pct = float64(p.Fetched) / float64(p.MaxPages) * 100.0
				if pct > 99 {
					pct = 99
				}
			}
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Progress = pct
				j.Message = fmt.Sprintf("Absorbed %d page(s) (%d unchanged, %d skipped, %d queued) via %s",
					p.Ingested, p.Unchanged, p.Skipped, p.Queued, p.Transport)
			})
		}

		finalProg, crawlErr := webacquire.Crawl(
			ctx,
			normReq,
			prof,
			func(page webacquire.PagePayload) (bool, error) {
				_, changed, iErr := eng.Know().Ingest(memory.KnowledgeIngestInput{
					Collection: col,
					Title:      page.Title,
					Content:    page.Content,
					SourceType: "web",
					SourceRef:  page.URL,
					Tags:       append([]string{"web", seedURL.Host}, normReq.Tags...),
					ChangeNote: "Absorbed via polite web crawl (" + normReq.Scope + ")",
					Provenance: "web-crawl:" + job.ID,
				})
				return changed, iErr
			},
			saveProgress,
		)
		saveProgress(finalProg)

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			if errors.Is(crawlErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				j.Status = "cancelled"
				j.Error = ""
				j.Message = fmt.Sprintf("Crawl stopped by user (%d page(s) absorbed into %s)", finalProg.Ingested, col)
			} else if crawlErr != nil {
				j.Status = "failed"
				j.Error = crawlErr.Error()
				j.Message = "Web crawl failed"
			} else {
				j.Status = "succeeded"
				j.Progress = 100
				j.Message = fmt.Sprintf("Completed: %d new/updated, %d unchanged, %d skipped into %s via %s",
					finalProg.Ingested, finalProg.Unchanged, finalProg.Skipped, col, finalProg.Transport)
			}
			j.FinishedAt = time.Now().UTC()
		})
	}()

	return job, nil
}

func (s *Service) ListWebCrawlJobs(limit int) []WebCrawlJobView {
	if s == nil || s.Jobs == nil {
		return []WebCrawlJobView{}
	}
	if limit <= 0 {
		limit = 20
	}
	all := s.Jobs.List("", 0)
	s.webCrawlMu.RLock()
	defer s.webCrawlMu.RUnlock()
	out := make([]WebCrawlJobView, 0, limit)
	for _, j := range all {
		if j.Type != "knowledge.crawl" {
			continue
		}
		view := WebCrawlJobView{Job: j}
		if p, ok := s.webCrawlLogs[j.ID]; ok {
			cp := p
			cp.Log = append([]webacquire.AcquisitionLogEntry(nil), p.Log...)
			view.Progress = &cp
		}
		out = append(out, view)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (s *Service) GetWebCrawlJob(id string) (WebCrawlJobView, bool) {
	if s == nil || s.Jobs == nil {
		return WebCrawlJobView{}, false
	}
	j, ok := s.Jobs.Get(id)
	if !ok || j.Type != "knowledge.crawl" {
		return WebCrawlJobView{}, false
	}
	s.webCrawlMu.RLock()
	defer s.webCrawlMu.RUnlock()
	view := WebCrawlJobView{Job: j}
	if p, found := s.webCrawlLogs[j.ID]; found {
		cp := p
		cp.Log = append([]webacquire.AcquisitionLogEntry(nil), p.Log...)
		view.Progress = &cp
	}
	return view, true
}
