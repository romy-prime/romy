package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"romy/internal/jobs"
	"romy/internal/restore"
)

func (s *Service) restoreManager() *restore.Manager {
	if s == nil {
		return nil
	}
	s.restoreMu.Lock()
	defer s.restoreMu.Unlock()
	if s.restoreMgr != nil {
		return s.restoreMgr
	}
	cfg := s.Config.Snapshot()
	layout := currentStorageLayout(cfg)
	runtimesRoot := strings.TrimSpace(layout.Runtimes)
	modelsRoot := strings.TrimSpace(layout.ModelsRoot)
	workRoot := ""
	if runtimesRoot == "" && strings.TrimSpace(s.stateDir) != "" {
		runtimesRoot = filepath.Join(s.stateDir, "runtimes")
	}
	if modelsRoot == "" && strings.TrimSpace(s.stateDir) != "" {
		modelsRoot = filepath.Join(s.stateDir, "models")
	}
	if strings.TrimSpace(s.stateDir) != "" {
		workRoot = filepath.Join(s.stateDir, "restore-work")
	} else if modelsRoot != "" {
		workRoot = filepath.Join(modelsRoot, "restore-work")
	}
	s.restoreMgr = restore.NewManager(runtimesRoot, modelsRoot, workRoot)
	s.restoreMgr.SetOutboundNetwork(s.OutboundHTTPClient, s.OutboundProxyEnv)
	return s.restoreMgr
}

func (s *Service) closeRestoreManager() {
	if s == nil {
		return
	}
	s.restoreMu.Lock()
	mgr := s.restoreMgr
	s.restoreMgr = nil
	s.restoreMu.Unlock()
	if mgr != nil {
		_ = mgr.Close()
	}
}

// RestoreStatus reports whether Romy's Vintage Video Restoration Studio is ready.
func (s *Service) RestoreStatus() (restore.Status, *jobs.Job) {
	mgr := s.restoreManager()
	if mgr == nil {
		return restore.Status{Note: "Romy Core service is not initialized"}, nil
	}
	st := mgr.Status()
	var activeInstall *jobs.Job
	if s.Jobs != nil {
		for _, j := range s.Jobs.List("", 15) {
			if j.Type == "restore.install" {
				cp := j
				activeInstall = &cp
				break
			}
		}
	}
	return st, activeInstall
}

// InstallRestoreRuntime downloads Real-ESRGAN weights (and installs spandrel if missing).
func (s *Service) InstallRestoreRuntime() (jobs.Job, error) {
	if s == nil || s.Jobs == nil {
		return jobs.Job{}, errors.New("job manager is not initialized")
	}
	mgr := s.restoreManager()
	if mgr == nil {
		return jobs.Job{}, errors.New("restore manager is unavailable")
	}
	for _, j := range s.Jobs.List("", 15) {
		if j.Type == "restore.install" && (j.Status == "queued" || j.Status == "running") {
			return j, nil
		}
	}
	job, err := s.Jobs.Create(jobs.Job{
		Type:    "restore.install",
		Name:    "Install Video Restoration Runtime & Real-ESRGAN Weights",
		Status:  "queued",
		Message: "Preparing CUDA FP16 video restoration weights…",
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

		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.Status = "running"
			j.StartedAt = time.Now().UTC()
		})
		installErr := mgr.InstallWeights(ctx, func(pct float64, msg string) {
			_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
				j.Progress = pct
				j.Message = msg
			})
		})
		_ = s.Jobs.Update(job.ID, func(j *jobs.Job) {
			j.FinishedAt = time.Now().UTC()
			if installErr != nil {
				j.Status = "failed"
				j.Error = installErr.Error()
				j.Message = "Video restoration runtime install failed."
			} else {
				j.Status = "succeeded"
				j.Progress = 100
				j.Message = "Video restoration runtime & weights installed."
			}
		})
	}()
	return job, nil
}

// RestoreUploadsDir returns the staging root for browser-uploaded videos.
func (s *Service) RestoreUploadsDir() string {
	mgr := s.restoreManager()
	if mgr == nil {
		return ""
	}
	return mgr.UploadsRoot()
}

// StartRestoreJob kicks off a single-file or folder video restoration job and
// mirrors its status into Romy's global Settings & Jobs ledger.
func (s *Service) StartRestoreJob(req restore.StartRequest) (restore.Job, error) {
	mgr := s.restoreManager()
	if mgr == nil {
		return restore.Job{}, errors.New("restore manager is unavailable")
	}

	var coreJobID string
	if s.Jobs != nil {
		name := strings.TrimSpace(req.OriginalName)
		if name == "" {
			name = filepath.Base(strings.TrimSpace(req.InputPath))
		}
		if name == "" {
			name = "video"
		}
		label := "Restore Video: " + name
		if req.PreviewSec > 0 {
			label = "Restore Preview: " + name
		}
		if cj, err := s.Jobs.Create(jobs.Job{
			Type:      "video.restore",
			Name:      label,
			Status:    "running",
			StartedAt: time.Now().UTC(),
			Message:   "Launching CUDA FP16 video restoration…",
		}); err == nil {
			coreJobID = cj.ID
		}
	}

	rJob, err := mgr.StartJob(req, func(rj restore.Job) {
		if s.Jobs == nil || coreJobID == "" {
			return
		}
		_ = s.Jobs.Update(coreJobID, func(j *jobs.Job) {
			j.Progress = rj.Percent
			j.Message = rj.Message
			switch rj.Status {
			case "completed":
				j.Status = "succeeded"
				j.Progress = 100
				j.FinishedAt = time.Now().UTC()
			case "failed":
				j.Status = "failed"
				j.Error = rj.Error
				j.FinishedAt = time.Now().UTC()
			case "cancelled":
				j.Status = "cancelled"
				j.Error = rj.Error
				j.FinishedAt = time.Now().UTC()
			}
		})
	})
	if err != nil && s.Jobs != nil && coreJobID != "" {
		_ = s.Jobs.Update(coreJobID, func(j *jobs.Job) {
			j.Status = "failed"
			j.Error = err.Error()
			j.FinishedAt = time.Now().UTC()
		})
	}
	return rJob, err
}

func (s *Service) ListRestoreJobs() []restore.Job {
	mgr := s.restoreManager()
	if mgr == nil {
		return []restore.Job{}
	}
	return mgr.ListJobs()
}

func (s *Service) GetRestoreJob(id string) (restore.Job, bool) {
	mgr := s.restoreManager()
	if mgr == nil {
		return restore.Job{}, false
	}
	return mgr.GetJob(id)
}

func (s *Service) CancelRestoreJob(id string) (restore.Job, error) {
	mgr := s.restoreManager()
	if mgr == nil {
		return restore.Job{}, errors.New("restore manager is unavailable")
	}
	return mgr.CancelJob(id)
}

func (s *Service) DeleteRestoreJob(id string) error {
	mgr := s.restoreManager()
	if mgr == nil {
		return errors.New("restore manager is unavailable")
	}
	return mgr.DeleteJob(id)
}

func (s *Service) ResolveRestoreOutputFile(id string, index int, compare bool) (string, error) {
	mgr := s.restoreManager()
	if mgr == nil {
		return "", errors.New("restore manager is unavailable")
	}
	return mgr.ResolveOutputFile(id, index, compare)
}
