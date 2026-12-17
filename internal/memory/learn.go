package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// curationCandidate is the advisory structured output proposed by romy-think's
// Context Manager worker (LLM or deterministic fallback) before romy-learn's
// deterministic policy gate validates and commits it.
type curationCandidate struct {
	Action            string   `json:"action"` // new, correction, conflict, tentative
	Kind              string   `json:"kind"`   // fact, preference, experience, concept, session_note
	Title             string   `json:"title"`
	Content           string   `json:"content"`
	Summary           string   `json:"summary,omitempty"`
	Tags              []string `json:"tags,omitempty"`
	Confidence        float64  `json:"confidence"`
	Importance        float64  `json:"importance"`
	PromoteKnowledge  bool     `json:"promote_knowledge,omitempty"`
	KnowledgeCol      string   `json:"knowledge_collection,omitempty"`
	RelatedToTitle    string   `json:"related_to,omitempty"`
	RelationType      string   `json:"relation_type,omitempty"`
	Rationale         string   `json:"rationale,omitempty"`
}

type curationBatchProposal struct {
	SessionSummary string              `json:"session_summary"`
	Candidates     []curationCandidate `json:"candidates"`
}

// ConsolidateIdleSessions checks Layer 1 transient sessions that have been idle
// for at least policy.IdleConsolidateSeconds and runs romy-learn's batch
// curation workflow on each.
func (e *Engine) ConsolidateIdleSessions(ctx context.Context, now time.Time) (ConsolidationReport, error) {
	if e == nil || e.hot == nil || e.store == nil {
		return ConsolidationReport{}, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	idleDur := time.Duration(e.policy.EffectiveIdleConsolidateSeconds()) * time.Second
	idle := e.hot.IdleSessions(idleDur, now)
	if len(idle) == 0 {
		return ConsolidationReport{RanAt: now}, nil
	}
	return e.consolidateSessionsMap(ctx, idle, now)
}

// ConsolidateNow immediately consolidates a specific session (if sessionID != "")
// or all dirty transient sessions + any pending curation queue jobs.
func (e *Engine) ConsolidateNow(ctx context.Context, sessionID string, extraTurns []TransientTurn) (ConsolidationReport, error) {
	now := time.Now().UTC()
	if e == nil || e.store == nil {
		return ConsolidationReport{RanAt: now}, errors.New("memory engine is not initialized")
	}

	batch := map[string][]TransientTurn{}
	if strings.TrimSpace(sessionID) != "" {
		turns := e.hot.TransientTurns(sessionID)
		if len(extraTurns) > 0 {
			turns = append(turns, extraTurns...)
		}
		if len(turns) > 0 {
			batch[strings.TrimSpace(sessionID)] = turns
		}
	} else {
		batch = e.hot.AllDirtySessions()
		if len(extraTurns) > 0 {
			sid := "manual-batch"
			if extraTurns[0].SessionID != "" {
				sid = extraTurns[0].SessionID
			}
			batch[sid] = append(batch[sid], extraTurns...)
		}
	}

	rep, err := e.consolidateSessionsMap(ctx, batch, now)
	if err != nil {
		return rep, err
	}

	// Also drain any previously queued pending jobs (crash recovery!).
	pendingJobs, qErr := e.store.ListCurationQueue(QueuePending, 20)
	if qErr != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("list pending curation jobs: %v", qErr))
	} else {
		for _, job := range pendingJobs {
			var turns []TransientTurn
			if uErr := json.Unmarshal([]byte(job.Payload), &turns); uErr != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("decode pending curation job %s: %v", job.ID, uErr))
				job.Status, job.Error = QueueFailed, uErr.Error()
				if updateErr := e.store.UpdateCurationJob(job); updateErr != nil {
					rep.Errors = append(rep.Errors, fmt.Sprintf("mark curation job %s failed: %v", job.ID, updateErr))
				}
				continue
			}
			if len(turns) == 0 {
				continue
			}
			sub := e.processCurationJob(ctx, job, turns)
			mergeConsolidationReport(&rep, sub)
		}
	}
	return rep, nil
}

func (e *Engine) consolidateSessionsMap(ctx context.Context, sessions map[string][]TransientTurn, now time.Time) (ConsolidationReport, error) {
	rep := ConsolidationReport{RanAt: now}
	for sid, turns := range sessions {
		if len(turns) == 0 {
			continue
		}
		payload, _ := json.Marshal(turns)
		// Durable checkpoint in SQLite BEFORE processing so a crash never loses session context.
		job, err := e.store.EnqueueCuration(CurationJob{
			JobKind:   "session_consolidate",
			SessionID: sid,
			Status:    QueuePending,
			Payload:   string(payload),
		})
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("checkpoint %s: %v", sid, err))
			continue
		}
		sub := e.processCurationJob(ctx, job, turns)
		mergeConsolidationReport(&rep, sub)
		if len(sub.Errors) == 0 {
			e.hot.MarkConsolidated(sid, now)
		}
	}

	if rep.SessionsProcessed > 0 {
		e.mu.Lock()
		t := now
		e.lastConsolidation = &t
		e.mu.Unlock()
	}
	return rep, nil
}

func (e *Engine) processCurationJob(ctx context.Context, job CurationJob, turns []TransientTurn) ConsolidationReport {
	rep := ConsolidationReport{RanAt: time.Now().UTC(), SessionsProcessed: 1}

	job.Status = QueueRunning
	job.Attempts++
	if err := e.store.UpdateCurationJob(job); err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("start curation job %s: %v", job.ID, err))
		return rep
	}

	proposal, modelUsed, usedLLM := e.extractCurationProposal(ctx, turns)
	rep.ModelUsed = modelUsed
	rep.UsedLLM = usedLLM

	propJSON, _ := json.Marshal(proposal)
	job.ProposedJSON = string(propJSON)
	job.ModelUsed = modelUsed
	job.Summary = proposal.SessionSummary

	createdIDs := make([]string, 0, len(proposal.Candidates))
	needsReviewCandidates := make([]curationCandidate, 0)

	for _, cand := range proposal.Candidates {
		cand = normalizeCandidate(cand)
		if cand.Content == "" {
			continue
		}
		action := strings.ToLower(strings.TrimSpace(cand.Action))
		if action == "" {
			action = "new"
		}

		// romy-learn deterministic policy gate: low-confidence or uncertain claims
		// are never silently promoted as confirmed durable knowledge.
		if action == "tentative" || cand.Confidence < 0.72 {
			needsReviewCandidates = append(needsReviewCandidates, cand)
			rep.PendingReview++
			continue
		}

		// Look for existing related record for correction / conflict / relation linking.
		var matchRec *Record
		searchQ := cand.RelatedToTitle
		if searchQ == "" {
			searchQ = cand.Title
		}
		existing, queryErr := e.store.QueryRecords(QueryFilter{Query: searchQ, Limit: 3})
		if queryErr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("find related record for %q: %v", cand.Title, queryErr))
			continue
		} else if len(existing) > 0 {
			matchRec = &existing[0]
		}

		switch action {
		case "correction":
			if matchRec == nil {
				// No prior record found — treat as new confirmed fact.
				rec, existed, err := e.commitCandidateRecord(job.SessionID, cand, modelUsed)
				if err != nil {
					rep.Errors = append(rep.Errors, fmt.Sprintf("save correction candidate %q: %v", cand.Title, err))
				} else {
					if existed {
						rep.DuplicatesSkipped++
					} else {
						rep.RecordsCreated++
						createdIDs = append(createdIDs, rec.ID)
					}
				}
				continue
			}
			// High-impact correction requires high confidence; otherwise stage for review.
			if cand.Confidence < 0.80 {
				needsReviewCandidates = append(needsReviewCandidates, cand)
				rep.PendingReview++
				continue
			}
			corr := cand.Content
			if _, err := e.store.UpdateMetadata(matchRec.ID, UpdateRecordInput{
				CorrectionText: &corr,
				Rationale:      nonEmpty(cand.Rationale, "Consolidated correction from session "+job.SessionID),
			}); err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("save correction for %q: %v", cand.Title, err))
			} else {
				rep.RevisionsAdded++
			}

		case "conflict":
			if matchRec != nil {
				alt := cand.Content
				if _, err := e.store.UpdateMetadata(matchRec.ID, UpdateRecordInput{
					Alternative: &alt,
					Rationale:   nonEmpty(cand.Rationale, "Conflicting/alternative claim preserved without overwriting original"),
				}); err != nil {
					rep.Errors = append(rep.Errors, fmt.Sprintf("save conflict revision for %q: %v", cand.Title, err))
				} else {
					rep.RevisionsAdded++
				}
				// Also store as linked record with conflicts_with relation so both perspectives stay searchable.
				cand.Kind = nonEmpty(cand.Kind, KindFact)
				rec, existed, err := e.commitCandidateRecord(job.SessionID, cand, modelUsed)
				if err != nil {
					rep.Errors = append(rep.Errors, fmt.Sprintf("save conflicting record %q: %v", cand.Title, err))
				} else if !existed {
					rep.RecordsCreated++
					createdIDs = append(createdIDs, rec.ID)
					if _, rErr := e.store.AddRelation(Relation{
						FromID:     rec.ID,
						ToID:       matchRec.ID,
						RelType:    "conflicts_with",
						Weight:     cand.Confidence,
						Rationale:  nonEmpty(cand.Rationale, "Preserved alternative interpretation"),
						Provenance: "romy-learn:" + job.ID,
					}); rErr != nil {
						rep.Errors = append(rep.Errors, fmt.Sprintf("link conflict record %q: %v", cand.Title, rErr))
					} else {
						rep.RelationsAdded++
					}
				}
			} else {
				needsReviewCandidates = append(needsReviewCandidates, cand)
				rep.PendingReview++
			}

		default: // "new"
			rec, existed, err := e.commitCandidateRecord(job.SessionID, cand, modelUsed)
			if err != nil {
				rep.Errors = append(rep.Errors, err.Error())
				continue
			}
			if existed {
				rep.DuplicatesSkipped++
			} else {
				rep.RecordsCreated++
				createdIDs = append(createdIDs, rec.ID)
				if matchRec != nil && matchRec.ID != rec.ID {
					relType := nonEmpty(cand.RelationType, "relates_to")
					if _, rErr := e.store.AddRelation(Relation{
						FromID:     rec.ID,
						ToID:       matchRec.ID,
						RelType:    relType,
						Weight:     0.75,
						Rationale:  nonEmpty(cand.Rationale, "Extracted concept relationship"),
						Provenance: "romy-learn:" + job.ID,
					}); rErr != nil {
						rep.Errors = append(rep.Errors, fmt.Sprintf("link record %q: %v", cand.Title, rErr))
					} else {
						rep.RelationsAdded++
					}
				}
			}

			// Promote high-confidence durable knowledge into romy-know (versioned, non-destructive).
			// Supports romy-learn self-learning topic creation when a distinct project/domain slug is proposed.
			if cand.PromoteKnowledge && cand.Confidence >= 0.85 && e.know != nil {
				col, displayName := normalizeLearnedTopic(cand.KnowledgeCol)
				if col != "learned" && col != "general" {
					exists := false
					cols, cErr := e.know.Collections()
					if cErr != nil {
						rep.Errors = append(rep.Errors, fmt.Sprintf("list knowledge collections for %q: %v", cand.Title, cErr))
						continue
					}
					for _, existing := range cols {
						if strings.EqualFold(existing.Name, col) {
							exists = true
							break
						}
					}
					if !exists {
						enabled := true
						if _, collectionErr := e.know.UpsertCollection(KnowledgeCollectionInput{
							Name:        col,
							DisplayName: displayName,
							Description: fmt.Sprintf("Self-learned Knowledge Base topic created automatically by romy-learn from session %s.", job.SessionID),
							Tags:        []string{"auto-learned", col},
							Enabled:     &enabled,
						}); collectionErr != nil {
							rep.Errors = append(rep.Errors, fmt.Sprintf("create knowledge collection %q: %v", col, collectionErr))
							continue
						}
					}
				}
				if _, changed, kErr := e.know.Ingest(KnowledgeIngestInput{
					Collection: col,
					Title:      cand.Title,
					Content:    cand.Content,
					SourceType: "session_promotion",
					SourceRef:  "memory:" + rec.ID,
					Tags:       cand.Tags,
					ChangeNote: "Promoted by romy-learn from session " + job.SessionID,
					Provenance: fmt.Sprintf("session=%s model=%s confidence=%.2f", job.SessionID, nonEmpty(modelUsed, "deterministic"), cand.Confidence),
				}); kErr != nil {
					rep.Errors = append(rep.Errors, fmt.Sprintf("promote %q to knowledge collection %q: %v", cand.Title, col, kErr))
				} else if changed {
					rep.KnowledgePromoted++
				}
			}
		}
	}

	// Link co-extracted items from the same session batch so related concepts form a navigable graph.
	for i := 1; i < len(createdIDs); i++ {
		if _, err := e.store.AddRelation(Relation{
			FromID:     createdIDs[i],
			ToID:       createdIDs[0],
			RelType:    "relates_to",
			Weight:     0.65,
			Rationale:  "Co-observed in session " + job.SessionID,
			Provenance: "romy-learn:" + job.ID,
		}); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("link co-extracted records in session %s: %v", job.SessionID, err))
		} else {
			rep.RelationsAdded++
		}
	}

	// If any candidates require human review, persist a review job cleanly.
	if len(needsReviewCandidates) > 0 {
		revBytes, _ := json.Marshal(needsReviewCandidates)
		if _, enqueueErr := e.store.EnqueueCuration(CurationJob{
			JobKind:      "review_candidate",
			SessionID:    job.SessionID,
			Status:       QueueNeedsReview,
			ProposedJSON: string(revBytes),
			Summary:      fmt.Sprintf("%d tentative/conflicting item(s) awaiting confirmation", len(needsReviewCandidates)),
			ModelUsed:    modelUsed,
		}); enqueueErr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("queue review candidates for session %s: %v", job.SessionID, enqueueErr))
		}
	}

	job.ProposedJSON = string(propJSON)
	if len(rep.Errors) > 0 {
		job.Status = QueueFailed
		job.Error = strings.Join(rep.Errors, "; ")
	} else {
		job.Status = QueueCompleted
		job.Error = ""
	}
	if err := e.store.UpdateCurationJob(job); err != nil {
		rep.Errors = append(rep.Errors, fmt.Sprintf("finish curation job %s: %v", job.ID, err))
	}
	return rep
}

func (e *Engine) commitCandidateRecord(sessionID string, cand curationCandidate, modelUsed string) (Record, bool, error) {
	now := time.Now().UTC()
	rec := Record{
		Tier:       TierWarm,
		Kind:       cand.Kind,
		Modality:   ModalityText,
		Title:      cand.Title,
		Content:    cand.Content,
		RawContent: cand.Content,
		Summary:    nonEmpty(cand.Summary, truncateRunes(cand.Content, 160)),
		Tags:       normalizeTags(cand.Tags),
		Provenance: Provenance{
			SourceType:      "curation",
			SourceSessionID: sessionID,
			ObservedAt:      now,
			Confidence:      cand.Confidence,
			Confirmation:    ConfirmConfirmed,
			ModelUsed:       nonEmpty(modelUsed, "deterministic"),
			Notes:           cand.Rationale,
		},
		Importance:     cand.Importance,
		LastAccessedAt: now,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	saved, existed, err := e.store.UpsertRecord(rec, nil)
	if err == nil && saved.Importance >= 0.7 {
		e.hot.Stage(saved)
	}
	return saved, existed, err
}

// ReviewCurationJob lets the user approve or dismiss a pending/needs_review
// curation job created by romy-learn's confirmation gate.
func (e *Engine) ReviewCurationJob(jobID, decision string) (CurationJob, int, error) {
	if e == nil || e.store == nil {
		return CurationJob{}, 0, errors.New("memory engine is not initialized")
	}
	job, found, err := e.store.GetCurationJob(jobID)
	if err != nil {
		return CurationJob{}, 0, err
	}
	if !found {
		return CurationJob{}, 0, fmt.Errorf("curation job %q not found", jobID)
	}
	switch strings.ToLower(strings.TrimSpace(decision)) {
	case "approve", "confirm":
		var cands []curationCandidate
		if err := json.Unmarshal([]byte(job.ProposedJSON), &cands); err != nil {
			// Also accept a full curationBatchProposal shape.
			var batch curationBatchProposal
			if bErr := json.Unmarshal([]byte(job.ProposedJSON), &batch); bErr != nil {
				return CurationJob{}, 0, fmt.Errorf("decode review candidates for job %s: %w", job.ID, err)
			}
			cands = batch.Candidates
		}
		if len(cands) == 0 {
			return CurationJob{}, 0, fmt.Errorf("curation job %s contains no review candidates", job.ID)
		}
		committed := 0
		var commitErrors []string
		for _, c := range cands {
			c = normalizeCandidate(c)
			if c.Content == "" {
				continue
			}
			c.Confidence = 1.0
			_, existed, cErr := e.commitCandidateRecord(job.SessionID, c, job.ModelUsed)
			if cErr != nil {
				commitErrors = append(commitErrors, fmt.Sprintf("%q: %v", c.Title, cErr))
			} else if !existed {
				committed++
			}
		}
		if len(commitErrors) > 0 {
			job.Status = QueueFailed
			job.Error = strings.Join(commitErrors, "; ")
			job.Summary = fmt.Sprintf("Approval incomplete (%d record(s) committed)", committed)
		} else {
			job.Status = QueueCompleted
			job.Error = ""
			job.Summary = fmt.Sprintf("Approved by owner (%d record(s) committed)", committed)
		}
		if updateErr := e.store.UpdateCurationJob(job); updateErr != nil {
			return job, committed, fmt.Errorf("update approved curation job %s: %w", job.ID, updateErr)
		}
		if len(commitErrors) > 0 {
			return job, committed, fmt.Errorf("one or more review candidates could not be committed: %s", job.Error)
		}
		return job, committed, nil

	case "dismiss", "reject":
		job.Status = QueueDismissed
		job.Error = ""
		job.Summary = "Dismissed by owner"
		if updateErr := e.store.UpdateCurationJob(job); updateErr != nil {
			return job, 0, fmt.Errorf("update dismissed curation job %s: %w", job.ID, updateErr)
		}
		return job, 0, nil

	default:
		return CurationJob{}, 0, fmt.Errorf("unsupported review decision %q (expected approve or dismiss)", decision)
	}
}

// ListCurationQueue lists durable backlog and review jobs.
func (e *Engine) ListCurationQueue(status string, limit int) ([]CurationJob, error) {
	if e == nil || e.store == nil {
		return nil, errors.New("memory engine is not initialized")
	}
	return e.store.ListCurationQueue(status, limit)
}

// extractCurationProposal invokes the managed Context Manager model (Role 2)
// when available, falling back cleanly to deterministic rule-based extraction.
func (e *Engine) extractCurationProposal(ctx context.Context, turns []TransientTurn) (curationBatchProposal, string, bool) {
	if e.runner != nil {
		var transcript strings.Builder
		for _, t := range turns {
			limit := 600
			if strings.EqualFold(strings.TrimSpace(t.Role), "research") {
				limit = 4000
			}
			fmt.Fprintf(&transcript, "%s: %s\n", strings.ToUpper(t.Role), truncateRunes(t.Content, limit))
		}
		sys := `You are Romy's Context Manager worker (romy-think / romy-learn).
Analyze the conversation snippet and return ONE valid JSON object only (no markdown):
{
  "session_summary": "short 1-sentence summary",
  "candidates": [
    {
      "action": "new"|"correction"|"conflict"|"tentative",
      "kind": "fact"|"preference"|"experience"|"concept"|"session_note",
      "title": "short title",
      "content": "cleaned, self-contained durable statement",
      "tags": ["tag1","tag2"],
      "confidence": 0.0-1.0,
      "importance": 0.0-1.0,
      "promote_knowledge": true|false,
      "knowledge_collection": "learned or concise lowercase-hyphen topic slug (e.g. gentoo, esp-idf, romy-architecture)",
      "related_to": "optional related concept/title",
      "relation_type": "relates_to"|"corrects"|"conflicts_with",
      "rationale": "brief reason"
    }
  ]
}
Rules:
- Extract ONLY durable preferences, project facts, decisions, lessons, or corrections worth remembering across sessions. Skip pleasantries and transient chatter.
- For RESEARCH artifacts, compare the supplied source evidence with the synthesis, identify corroboration, disagreement, and gaps, and propose only traceable conclusions. Mark unverified conclusions tentative; preserve source references in the candidate content.
- When durable technical knowledge clearly belongs to a dedicated project or domain, set "knowledge_collection" to a clean lowercase-hyphen topic slug so romy-learn can organize or create that Topic Knowledge Base automatically; otherwise use "learned".
- Mark uncertain claims as "tentative" with confidence < 0.7.
- Never invent facts not present in the transcript. Output JSON only.`

		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if res, err := e.runner.RunRolePrompt(cctx, "context.curate", sys, transcript.String(), 480); err == nil {
			if parsed, ok := parseCurationProposalJSON(res.Content); ok {
				// The model may omit or misclassify a research artifact. Always
				// append a deterministic, review-only evidence record so Learn
				// receives the source bundle even when model curation is imperfect.
				deterministic := deterministicExtractProposal(turns)
				for _, candidate := range deterministic.Candidates {
					if candidate.Action != "tentative" || !containsTag(candidate.Tags, "research") {
						continue
					}
					alreadyIncluded := false
					for _, existing := range parsed.Candidates {
						if strings.EqualFold(strings.TrimSpace(existing.Title), strings.TrimSpace(candidate.Title)) {
							alreadyIncluded = true
							break
						}
					}
					if !alreadyIncluded {
						parsed.Candidates = append(parsed.Candidates, candidate)
					}
				}
				return parsed, res.Model, true
			}
		}
	}
	return deterministicExtractProposal(turns), "deterministic", false
}

func containsTag(tags []string, target string) bool {
	for _, tag := range tags {
		if strings.EqualFold(strings.TrimSpace(tag), target) {
			return true
		}
	}
	return false
}

func parseCurationProposalJSON(raw string) (curationBatchProposal, bool) {
	clean := strings.TrimSpace(raw)
	if start := strings.IndexByte(clean, '{'); start >= 0 {
		if end := strings.LastIndexByte(clean, '}'); end > start {
			clean = clean[start : end+1]
		}
	}
	var out curationBatchProposal
	if err := json.Unmarshal([]byte(clean), &out); err != nil {
		return curationBatchProposal{}, false
	}
	if strings.TrimSpace(out.SessionSummary) == "" && len(out.Candidates) == 0 {
		return curationBatchProposal{}, false
	}
	return out, true
}

// deterministicExtractProposal provides reliable offline extraction of user
// preferences, explicit "remember" requests, project facts, and session notes
// whenever no local LLM pipe is active.
func deterministicExtractProposal(turns []TransientTurn) curationBatchProposal {
	var userMsgs []string
	cands := make([]curationCandidate, 0)

	for _, t := range turns {
		text := strings.TrimSpace(t.Content)
		if text == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(t.Role), "research") {
			// Research artifacts carry source-backed evidence and synthesis.
			// Keep them tentative until an explicit review; never auto-promote
			// a model-generated conclusion merely because its crawl succeeded.
			cands = append(cands, curationCandidate{
				Action: "tentative",
				Kind: KindKnowledge,
				Title: "Research review: " + truncateRunes(text, 54),
				Content: truncateRunes(text, 4000),
				Tags: append([]string{"research", "source-backed", "needs-review"}, extractSearchTokens(text)...),
				Confidence: 0.70,
				Importance: 0.80,
				Rationale: "Source evidence and agent synthesis submitted to Learn for review; not auto-confirmed",
			})
			continue
		}
		if t.Role != "user" {
			continue
		}
		userMsgs = append(userMsgs, text)
		low := strings.ToLower(text)

		switch {
		case strings.Contains(low, "remember that") || strings.Contains(low, "remember:") || strings.Contains(low, "don't forget"):
			cands = append(cands, curationCandidate{
				Action:           "new",
				Kind:             KindFact,
				Title:            truncateRunes(text, 64),
				Content:          text,
				Tags:             extractSearchTokens(text),
				Confidence:       0.92,
				Importance:       0.85,
				PromoteKnowledge: true,
				KnowledgeCol:     "learned",
				Rationale:        "Explicit user remember instruction",
			})
		case strings.Contains(low, "i prefer ") || strings.Contains(low, "my preference") || strings.Contains(low, "always use ") || strings.Contains(low, "i like using "):
			cands = append(cands, curationCandidate{
				Action:           "new",
				Kind:             KindPreference,
				Title:            "Preference: " + truncateRunes(text, 54),
				Content:          text,
				Tags:             append([]string{"preference"}, extractSearchTokens(text)...),
				Confidence:       0.88,
				Importance:       0.82,
				PromoteKnowledge: true,
				KnowledgeCol:     "preferences",
				Rationale:        "Detected user preference statement",
			})
		case strings.Contains(low, "actually,") || strings.Contains(low, "correction:") || strings.Contains(low, "changed to "):
			cands = append(cands, curationCandidate{
				Action:     "correction",
				Kind:       KindFact,
				Title:      truncateRunes(text, 64),
				Content:    text,
				Tags:       extractSearchTokens(text),
				Confidence: 0.76, // held for confirmation unless elevated
				Importance: 0.75,
				Rationale:  "Detected candidate correction statement",
			})
		case len(text) >= 48 && (strings.Contains(low, "my ") || strings.Contains(low, "we use ") || strings.Contains(low, "our ") || strings.Contains(low, "project ")):
			cands = append(cands, curationCandidate{
				Action:     "new",
				Kind:       KindExperience,
				Title:      truncateRunes(text, 64),
				Content:    text,
				Tags:       extractSearchTokens(text),
				Confidence: 0.78,
				Importance: 0.65,
				Rationale:  "Extracted project/context note",
			})
		}
	}

	summary := "Consolidated conversation session"
	if len(userMsgs) > 0 {
		summary = "Session covering: " + truncateRunes(userMsgs[0], 110)
	}
	if len(cands) == 0 && len(userMsgs) > 0 {
		combined := strings.Join(userMsgs, " | ")
		if len(combined) >= 24 {
			cands = append(cands, curationCandidate{
				Action:     "new",
				Kind:       KindSessionNote,
				Title:      "Session note: " + truncateRunes(userMsgs[0], 54),
				Content:    truncateRunes(combined, 480),
				Tags:       extractSearchTokens(combined),
				Confidence: 0.75,
				Importance: 0.50,
				Rationale:  "Session continuity note",
			})
		}
	}
	return curationBatchProposal{
		SessionSummary: summary,
		Candidates:     cands,
	}
}

func normalizeCandidate(c curationCandidate) curationCandidate {
	c.Content = strings.TrimSpace(c.Content)
	c.Title = strings.TrimSpace(c.Title)
	if c.Title == "" && c.Content != "" {
		c.Title = truncateRunes(c.Content, 64)
	}
	switch strings.ToLower(strings.TrimSpace(c.Kind)) {
	case KindFact, KindPreference, KindExperience, KindSessionNote, KindConcept, KindKnowledge:
		c.Kind = strings.ToLower(strings.TrimSpace(c.Kind))
	default:
		c.Kind = KindFact
	}
	if c.Confidence <= 0 {
		c.Confidence = 0.75
	}
	if c.Confidence > 1 {
		c.Confidence = 1
	}
	if c.Importance <= 0 {
		c.Importance = 0.6
	}
	if c.Importance > 1 {
		c.Importance = 1
	}
	c.Tags = normalizeTags(c.Tags)
	return c
}

func mergeConsolidationReport(dst *ConsolidationReport, src ConsolidationReport) {
	dst.SessionsProcessed += src.SessionsProcessed
	dst.RecordsCreated += src.RecordsCreated
	dst.RevisionsAdded += src.RevisionsAdded
	dst.RelationsAdded += src.RelationsAdded
	dst.KnowledgePromoted += src.KnowledgePromoted
	dst.PendingReview += src.PendingReview
	dst.DuplicatesSkipped += src.DuplicatesSkipped
	if src.ModelUsed != "" {
		dst.ModelUsed = src.ModelUsed
	}
	if src.UsedLLM {
		dst.UsedLLM = true
	}
	dst.Errors = append(dst.Errors, src.Errors...)
}

// normalizeLearnedTopic sanitizes a proposed romy-learn topic into a safe lowercase
// hyphenated collection slug and a clean human-readable display name.
func normalizeLearnedTopic(raw string) (slug, displayName string) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "learned", "Learned"
	}
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if r == '-' || r == '_' || r == ' ' || r == '/' {
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	slug = strings.Trim(b.String(), "-")
	if slug == "" {
		return "learned", "Learned"
	}
	if len(slug) > 48 {
		slug = strings.Trim(slug[:48], "-")
	}
	parts := strings.Split(slug, "-")
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return slug, strings.Join(parts, " ")
}
