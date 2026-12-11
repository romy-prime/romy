package memory

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// HotTier manages Layer 1 (Transient Live Context) and Layer 2 (Volatile RAM
// Working Memory backed by hardware-aware tmpfs).
//
// Deliberately ephemeral: zero SSD writes happen during hot caching, reads, or
// LRU eviction. Durable source records always remain safely on Warm SSD or Deep HDD.
type HotTier struct {
	mu           sync.RWMutex
	enabled      bool
	mountPoint   string
	workingDir   string
	isTmpfs      bool
	fsType       string
	maxBytes     int64
	usedBytes    int64
	entries      map[string]*hotEntry
	transient    map[string]*transientSession
	note         string
}

type hotEntry struct {
	Record     Record
	SizeBytes  int64
	TouchedAt  time.Time
	CachePath  string
}

type transientSession struct {
	SessionID      string
	Turns          []TransientTurn
	LastActivity   time.Time
	ConsolidatedAt time.Time
	Dirty          bool
}

const maxTransientTurnsPerSession = 40

// NewHotTier initializes the volatile RAM working-memory cache and transient
// session buffer. When tmpfs is not yet mounted at mountPoint, it degrades
// cleanly to an in-memory working set without failing Core startup and reports
// the exact mount state honestly in diagnostics.
func NewHotTier(enabled bool, mountPoint string, maxSizeMB int) *HotTier {
	if maxSizeMB <= 0 {
		maxSizeMB = 512
	}
	ht := &HotTier{
		enabled:    enabled,
		mountPoint: strings.TrimSpace(mountPoint),
		maxBytes:   int64(maxSizeMB) * 1024 * 1024,
		entries:    make(map[string]*hotEntry),
		transient:  make(map[string]*transientSession),
	}
	ht.probeMount()
	return ht
}

func (h *HotTier) probeMount() {
	if !h.enabled {
		h.note = "Volatile RAM tmpfs tier disabled in config; using bounded in-process hot working set"
		return
	}
	if h.mountPoint == "" {
		h.note = "No tmpfs mount_point configured; using bounded in-process hot working set"
		return
	}
	fsType, mounted := detectMountFSType(h.mountPoint)
	h.fsType = fsType
	h.isTmpfs = mounted && (fsType == "tmpfs" || fsType == "ramfs")

	workDir := filepath.Join(h.mountPoint, "working-set")
	if h.isTmpfs {
		if err := os.MkdirAll(workDir, 0o750); err == nil && isDirWritable(workDir) {
			h.workingDir = workDir
			h.note = "Active tmpfs working-memory tier (volatile RAM — zero SSD write amplification)"
			return
		}
		h.note = "tmpfs mounted at " + h.mountPoint + " but not writable by current user; using in-process RAM working set"
		return
	}

	// If the directory exists and is writable (e.g., in tests or user-mode without root mount),
	// report honestly that it is not a kernel tmpfs mount and keep cache purely in process RAM
	// to guarantee zero unintended SSD writes!
	h.note = "Configured mount_point " + h.mountPoint + " is not currently a tmpfs mount (detected: " + nonEmpty(fsType, "unmounted") + "); keeping working set purely in process RAM to prevent SSD write amplification"
}

// Reconfigure updates mount/cap settings safely without losing active transient turns.
func (h *HotTier) Reconfigure(enabled bool, mountPoint string, maxSizeMB int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if maxSizeMB <= 0 {
		maxSizeMB = 512
	}
	h.enabled = enabled
	h.mountPoint = strings.TrimSpace(mountPoint)
	h.maxBytes = int64(maxSizeMB) * 1024 * 1024
	h.workingDir = ""
	h.isTmpfs = false
	h.fsType = ""
	h.probeMount()
	h.evictLocked()
}

// RecordTransientTurn appends a live turn into Layer 1 and marks the session
// dirty for future idle consolidation by romy-learn.
func (h *HotTier) RecordTransientTurn(turn TransientTurn) {
	sid := strings.TrimSpace(turn.SessionID)
	if sid == "" {
		sid = "ephemeral"
	}
	if turn.Timestamp.IsZero() {
		turn.Timestamp = time.Now().UTC()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	sess, ok := h.transient[sid]
	if !ok {
		sess = &transientSession{SessionID: sid}
		h.transient[sid] = sess
	}
	sess.Turns = append(sess.Turns, turn)
	if len(sess.Turns) > maxTransientTurnsPerSession {
		sess.Turns = sess.Turns[len(sess.Turns)-maxTransientTurnsPerSession:]
	}
	sess.LastActivity = turn.Timestamp
	sess.Dirty = true
}

// TransientTurns returns a copy of recent Layer 1 turns for a session.
func (h *HotTier) TransientTurns(sessionID string) []TransientTurn {
	h.mu.RLock()
	defer h.mu.RUnlock()
	sess, ok := h.transient[strings.TrimSpace(sessionID)]
	if !ok || len(sess.Turns) == 0 {
		return nil
	}
	out := make([]TransientTurn, len(sess.Turns))
	copy(out, sess.Turns)
	return out
}

// IdleSessions returns sessions that have dirty transient turns and have been
// idle for at least idleAfter.
func (h *HotTier) IdleSessions(idleAfter time.Duration, now time.Time) map[string][]TransientTurn {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make(map[string][]TransientTurn)
	for sid, sess := range h.transient {
		if !sess.Dirty || len(sess.Turns) == 0 {
			continue
		}
		if now.Sub(sess.LastActivity) >= idleAfter {
			cp := make([]TransientTurn, len(sess.Turns))
			copy(cp, sess.Turns)
			out[sid] = cp
		}
	}
	return out
}

// AllDirtySessions returns all sessions with unconsolidated transient turns.
func (h *HotTier) AllDirtySessions() map[string][]TransientTurn {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make(map[string][]TransientTurn)
	for sid, sess := range h.transient {
		if !sess.Dirty || len(sess.Turns) == 0 {
			continue
		}
		cp := make([]TransientTurn, len(sess.Turns))
		copy(cp, sess.Turns)
		out[sid] = cp
	}
	return out
}

// MarkConsolidated clears the dirty flag on a session once romy-learn has
// checkpointed/consolidated its turns.
func (h *HotTier) MarkConsolidated(sessionID string, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if sess, ok := h.transient[strings.TrimSpace(sessionID)]; ok {
		sess.Dirty = false
		sess.ConsolidatedAt = at
	}
}

// Stage places a record in the volatile RAM working set (and mirrors to tmpfs
// when active), evicting LRU items if the configured RAM ceiling is exceeded.
func (h *HotTier) Stage(rec Record) int {
	h.mu.Lock()
	defer h.mu.Unlock()

	rec.HotCached = true
	raw, _ := json.Marshal(rec)
	size := int64(len(raw))
	if size == 0 {
		size = 128
	}

	if prev, exists := h.entries[rec.ID]; exists {
		h.usedBytes -= prev.SizeBytes
	}
	cachePath := ""
	if h.workingDir != "" && h.isTmpfs {
		cachePath = filepath.Join(h.workingDir, rec.ID+".json")
		_ = os.WriteFile(cachePath, raw, 0o640)
	}
	h.entries[rec.ID] = &hotEntry{
		Record:    rec,
		SizeBytes: size,
		TouchedAt: time.Now().UTC(),
		CachePath: cachePath,
	}
	h.usedBytes += size
	return h.evictLocked()
}

// Remove deletes an entry from the volatile working set (never touches durable storage).
func (h *HotTier) Remove(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if prev, ok := h.entries[id]; ok {
		h.usedBytes -= prev.SizeBytes
		if prev.CachePath != "" {
			_ = os.Remove(prev.CachePath)
		}
		delete(h.entries, id)
	}
}

// Contains reports whether record id is currently hot-staged in RAM.
func (h *HotTier) Contains(id string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := h.entries[id]
	return ok
}

// Search performs ultra-fast in-RAM lexical matching over staged hot working-set records.
func (h *HotTier) Search(terms []string, limit int) []Record {
	if limit <= 0 {
		limit = 6
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	type scored struct {
		rec   Record
		score float64
	}
	matches := make([]scored, 0)
	now := time.Now().UTC()
	for _, entry := range h.entries {
		haystack := strings.ToLower(entry.Record.Title + " " + entry.Record.Content + " " + entry.Record.Summary + " " + strings.Join(entry.Record.Tags, " "))
		hits := 0
		for _, t := range terms {
			if t != "" && strings.Contains(haystack, t) {
				hits++
			}
		}
		if hits == 0 {
			continue
		}
		score := float64(hits) + entry.Record.Importance*0.5 + float64(entry.Record.ReuseCount)*0.1
		if entry.Record.Pinned {
			score += 1.0
		}
		entry.TouchedAt = now
		matches = append(matches, scored{rec: entry.Record, score: score})
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].rec.LastAccessedAt.After(matches[j].rec.LastAccessedAt)
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]Record, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.rec)
	}
	return out
}

// EvictToBudget enforces the configured maxBytes limit via LRU eviction.
func (h *HotTier) EvictToBudget() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.evictLocked()
}

func (h *HotTier) evictLocked() int {
	if h.maxBytes <= 0 || h.usedBytes <= h.maxBytes {
		return 0
	}
	type pair struct {
		id    string
		entry *hotEntry
	}
	list := make([]pair, 0, len(h.entries))
	for id, e := range h.entries {
		list = append(list, pair{id: id, entry: e})
	}
	// Evict unpinned oldest-touched entries first.
	sort.Slice(list, func(i, j int) bool {
		if list[i].entry.Record.Pinned != list[j].entry.Record.Pinned {
			return !list[i].entry.Record.Pinned
		}
		return list[i].entry.TouchedAt.Before(list[j].entry.TouchedAt)
	})
	evicted := 0
	for _, p := range list {
		if h.usedBytes <= h.maxBytes {
			break
		}
		h.usedBytes -= p.entry.SizeBytes
		if p.entry.CachePath != "" {
			_ = os.Remove(p.entry.CachePath)
		}
		delete(h.entries, p.id)
		evicted++
	}
	if h.usedBytes < 0 {
		h.usedBytes = 0
	}
	return evicted
}

// TransientStatus returns Layer 1 status snapshot.
func (h *HotTier) TransientStatus() (LayerStatus, int) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	turns := 0
	var bytes int64
	for _, sess := range h.transient {
		turns += len(sess.Turns)
		for _, t := range sess.Turns {
			bytes += int64(len(t.Content) + len(t.Meta))
		}
	}
	return LayerStatus{
		Layer:       1,
		ID:          TierTransient,
		Name:        "Transient Context",
		Medium:      "In-process session stream",
		Active:      true,
		Volatile:    true,
		RecordCount: turns,
		UsedBytes:   bytes,
		Note:        "Active live-session buffer awaiting idle consolidation",
	}, len(h.transient)
}

// HotStatus returns Layer 2 status snapshot.
func (h *HotTier) HotStatus() LayerStatus {
	h.mu.RLock()
	defer h.mu.RUnlock()
	medium := "Process RAM (tmpfs fallback)"
	if h.isTmpfs && h.workingDir != "" {
		medium = "tmpfs (Volatile RAM)"
	}
	return LayerStatus{
		Layer:       2,
		ID:          TierHot,
		Name:        "Working Memory (RAM)",
		Medium:      medium,
		Active:      true,
		Volatile:    true,
		Path:        h.mountPoint,
		IsTmpfs:     h.isTmpfs && h.workingDir != "",
		RecordCount: len(h.entries),
		UsedBytes:   h.usedBytes,
		MaxBytes:    h.maxBytes,
		Note:        h.note,
	}
}

func detectMountFSType(targetPath string) (string, bool) {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return "", false
	}
	defer f.Close()

	cleanTarget := filepath.Clean(targetPath)
	bestLen := -1
	bestFS := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 {
			continue
		}
		mp := strings.ReplaceAll(fields[1], `\040`, " ")
		fsType := fields[2]
		if cleanTarget == mp || (mp != "/" && strings.HasPrefix(cleanTarget, mp+"/")) || (mp == "/" && strings.HasPrefix(cleanTarget, "/")) {
			if len(mp) > bestLen {
				bestLen = len(mp)
				bestFS = fsType
			}
		}
	}
	if bestLen < 0 {
		return "", false
	}
	return bestFS, true
}

func isDirWritable(dir string) bool {
	testPath := filepath.Join(dir, ".romy-probe")
	if err := os.WriteFile(testPath, []byte("ok"), 0o640); err != nil {
		return false
	}
	_ = os.Remove(testPath)
	return true
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
