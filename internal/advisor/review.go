package advisor

import (
	"fmt"
	"sort"
	"strings"
)

// ModelReviewItem provides an owner-friendly breakdown of one installed model
// or tool: what it is, how it helps in Romy's workflows, which compute pipes
// can run it, and whether Coach recommends keeping or trimming it.
type ModelReviewItem struct {
	ItemID          string   `json:"item_id"`
	Name            string   `json:"name"`
	InstallRef      string   `json:"install_ref"`
	Provider        string   `json:"provider"`
	Kind            string   `json:"kind"`
	Category        string   `json:"category"`
	RoleBucket      string   `json:"role_bucket"` // coach, fast_chat, heavy_chat, uncensored_chat, fast_code, heavy_code, image_fast, image_hq, embeddings, tool
	RoleLabel       string   `json:"role_label"`
	SizeBytes       uint64   `json:"size_bytes"`
	TierColor       string   `json:"tier_color"`
	CompatiblePipes []string `json:"compatible_pipes,omitempty"`
	AssignedRoles   []string `json:"assigned_roles,omitempty"`
	Workflows       []string `json:"workflows,omitempty"`
	HowItHelps      string   `json:"how_it_helps"`
	Verdict         string   `json:"verdict"` // keep, trim_candidate, incompatible
	VerdictReason   string   `json:"verdict_reason"`
	CanUninstall    bool     `json:"can_uninstall"`
}

// ModelOverlapGroup highlights two or more installed models serving the same
// workflow role or hardware tier, showing how much disk space can be reclaimed.
type ModelOverlapGroup struct {
	GroupLabel       string   `json:"group_label"`
	Models           []string `json:"models"`
	KeepSuggestion   string   `json:"keep_suggestion"`
	TrimSuggestions  []string `json:"trim_suggestions"`
	ReclaimableBytes uint64   `json:"reclaimable_bytes"`
	Explanation      string   `json:"explanation"`
}

// ModelStoreReview is Coach's complete audit of the user's installed model store.
type ModelStoreReview struct {
	HardwareTier          string              `json:"hardware_tier"`
	InstalledCount        int                 `json:"installed_count"`
	TotalStoreBytes       uint64              `json:"total_store_bytes"`
	PotentialSavingsBytes uint64              `json:"potential_savings_bytes"`
	Items                 []ModelReviewItem   `json:"items"`
	Overlaps              []ModelOverlapGroup `json:"overlaps"`
	CoachSummary          string              `json:"coach_summary"`
	UsedCoachLLM          bool                `json:"used_coach_llm"`
	CoachModelUsed        string              `json:"coach_model_used,omitempty"`
}

// BuildModelStoreReview inspects all installed items in the evaluated catalog
// together with Romy's current capability assignments to detect overlaps,
// quantify reclaimable disk space, and generate workflow explanations.
func BuildModelStoreReview(
	profile HardwareProfile,
	catalog []CatalogFitResult,
	assignments map[string]string, // capabilityID -> modelRef
) ModelStoreReview {
	rev := ModelStoreReview{
		HardwareTier: profile.TierLabel,
		Items:        make([]ModelReviewItem, 0),
		Overlaps:     make([]ModelOverlapGroup, 0),
	}

	// Build reverse map from canonical model ref -> assigned capability names.
	assignedByModel := map[string][]string{}
	for capID, modelRef := range assignments {
		key := reviewCanon(modelRef)
		if key == "" {
			continue
		}
		assignedByModel[key] = append(assignedByModel[key], friendlyCapLabel(capID))
	}
	for k := range assignedByModel {
		sort.Strings(assignedByModel[k])
	}

	for _, entry := range catalog {
		if !entry.AlreadyInstalled && entry.InstallState != "installed" {
			continue
		}
		if entry.Item.Kind == "runtime" {
			continue // runtimes are system engines, not model store bloat
		}
		it := entry.Item
		refKey := reviewCanon(it.InstallRef)
		assigned := assignedByModel[refKey]

		bucket, roleLabel, workflows, howItHelps := classifyModelWorkflowFit(it, entry)
		verdict := "keep"
		verdictReason := "Covers a distinct workflow role on your hardware."
		if len(assigned) > 0 {
			verdictReason = "Actively assigned (" + strings.Join(assigned, ", ") + ")."
		}
		if !entry.Selectable || entry.TierColor == "red" {
			verdict = "incompatible"
			verdictReason = "Cannot run on any compute pipe here (" + entry.Reason + ") — safe to remove and reclaim space."
		}

		canUninstall := it.Kind == "model" && (it.Provider == "ollama" || it.Provider == "comfyui") && len(assigned) == 0
		rev.Items = append(rev.Items, ModelReviewItem{
			ItemID:          it.ID,
			Name:            it.Name,
			InstallRef:      it.InstallRef,
			Provider:        it.Provider,
			Kind:            it.Kind,
			Category:        it.Category,
			RoleBucket:      bucket,
			RoleLabel:       roleLabel,
			SizeBytes:       it.WeightBytes,
			TierColor:       entry.TierColor,
			CompatiblePipes: append([]string(nil), entry.CompatiblePipeLabels...),
			AssignedRoles:   assigned,
			Workflows:       workflows,
			HowItHelps:      howItHelps,
			Verdict:         verdict,
			VerdictReason:   verdictReason,
			CanUninstall:    canUninstall,
		})
		rev.TotalStoreBytes += it.WeightBytes
	}

	rev.InstalledCount = len(rev.Items)

	// 1. Flag incompatible models immediately as reclaimable.
	var incompNames []string
	var incompBytes uint64
	for _, m := range rev.Items {
		if m.Verdict == "incompatible" {
			incompNames = append(incompNames, m.Name)
			incompBytes += m.SizeBytes
		}
	}
	if len(incompNames) > 0 {
		rev.Overlaps = append(rev.Overlaps, ModelOverlapGroup{
			GroupLabel:       "Incompatible Models (Won't Run on This Host)",
			Models:           incompNames,
			KeepSuggestion:   "None",
			TrimSuggestions:  incompNames,
			ReclaimableBytes: incompBytes,
			Explanation:      "These models exceed this machine's usable VRAM/RAM and cannot be scheduled on any compute pipe. Removing them reclaims disk space immediately with zero workflow loss.",
		})
		rev.PotentialSavingsBytes += incompBytes
	}

	// 2. Group runnable models by workflow role bucket to detect overlaps.
	buckets := map[string][]int{}
	for idx, m := range rev.Items {
		if m.Verdict == "incompatible" || m.Kind == "tool" {
			continue
		}
		buckets[m.RoleBucket] = append(buckets[m.RoleBucket], idx)
	}

	bucketOrder := []string{"coach", "fast_chat", "heavy_chat", "uncensored_chat", "fast_code", "heavy_code", "embeddings"}
	for _, bKey := range bucketOrder {
		idxs := buckets[bKey]
		if len(idxs) < 2 {
			continue
		}
		// Pick the strongest keeper: assigned role first, then highest pipe compatibility (green > orange), then newer/larger within tier.
		sort.SliceStable(idxs, func(i, j int) bool {
			a, b := rev.Items[idxs[i]], rev.Items[idxs[j]]
			if (len(a.AssignedRoles) > 0) != (len(b.AssignedRoles) > 0) {
				return len(a.AssignedRoles) > len(b.AssignedRoles)
			}
			if len(a.CompatiblePipes) != len(b.CompatiblePipes) {
				return len(a.CompatiblePipes) > len(b.CompatiblePipes)
			}
			return a.SizeBytes < b.SizeBytes
		})

		keeper := rev.Items[idxs[0]]
		var allNames []string
		var trimNames []string
		var reclaim uint64
		for k, idx := range idxs {
			allNames = append(allNames, rev.Items[idx].Name)
			if k == 0 {
				continue
			}
			if len(rev.Items[idx].AssignedRoles) > 0 {
				continue // never suggest trimming an actively assigned capability model
			}
			rev.Items[idx].Verdict = "trim_candidate"
			rev.Items[idx].VerdictReason = fmt.Sprintf("Overlaps with %s in %s — safe to trim if you want to save %s.", keeper.Name, keeper.RoleLabel, fmtReviewBytes(rev.Items[idx].SizeBytes))
			trimNames = append(trimNames, rev.Items[idx].Name)
			reclaim += rev.Items[idx].SizeBytes
		}
		if len(trimNames) > 0 {
			rev.Overlaps = append(rev.Overlaps, ModelOverlapGroup{
				GroupLabel:       keeper.RoleLabel + " Overlap",
				Models:           allNames,
				KeepSuggestion:   keeper.Name,
				TrimSuggestions:  trimNames,
				ReclaimableBytes: reclaim,
				Explanation:      fmt.Sprintf("%d installed models cover the same %s slot. Keeping %s (%s) preserves full coverage while trimming %s reclaims %s.", len(allNames), strings.ToLower(keeper.RoleLabel), keeper.Name, strings.Join(keeper.CompatiblePipes, "/"), strings.Join(trimNames, ", "), fmtReviewBytes(reclaim)),
			})
			rev.PotentialSavingsBytes += reclaim
		}
	}

	// 3. Check image checkpoint overlap (SD 1.5 + SDXL installed simultaneously).
	var sd15Idx, sdxlIdx = -1, -1
	for i, m := range rev.Items {
		if m.RoleBucket == "image_fast" {
			sd15Idx = i
		} else if m.RoleBucket == "image_hq" {
			sdxlIdx = i
		}
	}
	if sd15Idx >= 0 && sdxlIdx >= 0 {
		sd15 := &rev.Items[sd15Idx]
		sdxl := rev.Items[sdxlIdx]
		sd15.Verdict = "trim_candidate"
		sd15.VerdictReason = fmt.Sprintf("Optional trim: %s already covers crisp 1024×1024 image generation; keep SD 1.5 only if you want faster 512×512 drafts.", sdxl.Name)
		rev.Overlaps = append(rev.Overlaps, ModelOverlapGroup{
			GroupLabel:       "Image Generation Checkpoints (SD 1.5 vs SDXL)",
			Models:           []string{sd15.Name, sdxl.Name},
			KeepSuggestion:   sdxl.Name,
			TrimSuggestions:  []string{sd15.Name},
			ReclaimableBytes: sd15.SizeBytes,
			Explanation:      fmt.Sprintf("Both %s (fast 512×512 drafts, %s) and %s (high-detail 1024×1024 renders, %s) are installed. If you prefer crisp 1024px output every time, trimming %s frees %s.", sd15.Name, fmtReviewBytes(sd15.SizeBytes), sdxl.Name, fmtReviewBytes(sdxl.SizeBytes), sd15.Name, fmtReviewBytes(sd15.SizeBytes)),
		})
		rev.PotentialSavingsBytes += sd15.SizeBytes
	}

	// Sort items: trim/incompatible first or grouped cleanly by size/role.
	sort.SliceStable(rev.Items, func(i, j int) bool {
		return reviewVerdictRank(rev.Items[i].Verdict) < reviewVerdictRank(rev.Items[j].Verdict)
	})

	rev.CoachSummary = buildDeterministicReviewSummary(rev)
	return rev
}

func classifyModelWorkflowFit(it CatalogItem, fit CatalogFitResult) (bucket, roleLabel string, workflows []string, help string) {
	low := strings.ToLower(it.InstallRef + " " + it.Name)
	pipesText := "your available compute pipes"
	if len(fit.CompatiblePipeLabels) > 0 {
		pipesText = strings.Join(fit.CompatiblePipeLabels, " / ")
	}

	switch {
	case it.Kind == "tool" && it.Provider == "comfyui":
		return "tool", "Image Generation Engine", []string{"Image Generation"},
			"Local ComfyUI workflow backend managed by Romy. Executes SD 1.5 and SDXL image prompts automatically on " + pipesText + "."
	case it.Category == "image" && strings.Contains(low, "sdxl"):
		return "image_hq", "High-Resolution Image Checkpoint (1024×1024)", []string{"Image Generation (HD)"},
			"High-detail 1024×1024 Stable Diffusion XL checkpoint for polished artwork and scenes via ComfyUI on " + pipesText + "."
	case it.Category == "image":
		return "image_fast", "Fast Draft Image Checkpoint (512×512)", []string{"Image Generation (Fast Drafts)"},
			"Lightweight 512×512 Stable Diffusion 1.5 checkpoint for rapid visual ideation and quick renders via ComfyUI on " + pipesText + "."
	case it.Category == "embeddings":
		return "embeddings", "Embeddings & Semantic Search", []string{"Knowledge Base Search", "Memory Retrieval"},
			"Compact embedding model for semantic similarity and Knowledge Library indexing across " + pipesText + "."
	case isGrammarModel(it.InstallRef) || isGrammarModel(it.Name):
		return "grammar", "Grammar, Typo & Punctuation Specialist", []string{"Input Cleanup", "Proofreading"},
			"Dedicated grammatical error correction model that cleans typos, grammar, and punctuation with zero conversational filler on " + pipesText + "."
	case it.CoachEligible || it.Category == "coach" || (it.Category == "chat" && it.WeightBytes > 0 && it.WeightBytes <= 2800*miB):
		return "coach", "Coach, Routing & Fast Context Processing", []string{"Coach Intent Routing", "Input Autocorrect", "Memory Curation", "Quick Chat"},
			"Ultra-fast compact model ideal for Coach auto-routing, typo cleanup, and background romy-think/romy-learn context housekeeping on " + pipesText + "."
	case it.Category == "code" && it.WeightBytes >= 14*giB:
		return "heavy_code", "Workstation Deep Coding (32B-class)", []string{"Complex Refactoring", "Architecture & Multi-File Code"},
			"High-accuracy heavy coding model for tough debugging, architecture reviews, and complex refactors; runs on " + pipesText + "."
	case it.Category == "code":
		return "fast_code", "Everyday Coding Assistant", []string{"Code Generation", "Debugging", "Scripts"},
			"Dedicated fast coding model for responsive everyday programming, scripts, and debugging on " + pipesText + "."
	case strings.Contains(low, "dolphin"):
		return "uncensored_chat", "Unfiltered / Creative Chat", []string{"Creative Writing", "Open-Ended Brainstorming"},
			"Uncensored/steerable chat model suited for creative writing, roleplay, and unfiltered brainstorming on " + pipesText + "."
	case it.WeightBytes >= 14*giB:
		return "heavy_chat", "Heavy Reasoning & Deep Writing (20B–32B+)", []string{"Deep Analysis", "Long-Form Writing", "Complex Reasoning"},
			"Workstation-class heavyweight LLM for deep analysis and nuanced long-form output (slower throughput, higher quality) on " + pipesText + "."
	default:
		return "fast_chat", "Everyday General Chat & Proofreading", []string{"General Chat", "Proofreading", "Q&A"},
			"Balanced everyday conversational and writing model with snappy latency across " + pipesText + "."
	}
}

func buildDeterministicReviewSummary(rev ModelStoreReview) string {
	if rev.InstalledCount == 0 {
		return "Your managed model store is currently empty. Install a compact Coach model and an everyday chat or coding model from the green/orange rows above to get started."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Your Romy model store currently holds %d installed item(s) using %s on disk.", rev.InstalledCount, fmtReviewBytes(rev.TotalStoreBytes))
	if len(rev.Overlaps) == 0 {
		b.WriteString(" Everything looks lean and well-balanced with no obvious overlaps or wasted space!")
	} else {
		fmt.Fprintf(&b, " Coach found %d overlap/cleanup opportunity(ies) that could reclaim up to %s without losing workflow coverage.", len(rev.Overlaps), fmtReviewBytes(rev.PotentialSavingsBytes))
	}
	return b.String()
}

func friendlyCapLabel(capID string) string {
	switch capID {
	case "coach.advise":
		return "Coach"
	case "context.enrich":
		return "Context Enrich"
	case "context.curate":
		return "Context Curate"
	case "conversation.respond":
		return "Chat"
	case "text.proofread":
		return "Proofread"
	default:
		return capID
	}
}

func reviewCanon(ref string) string {
	r := strings.ToLower(strings.TrimSpace(ref))
	r = strings.TrimPrefix(r, "model:")
	r = strings.TrimSuffix(r, ":latest")
	return r
}

func reviewVerdictRank(v string) int {
	switch v {
	case "incompatible":
		return 0
	case "trim_candidate":
		return 1
	default:
		return 2
	}
}

func fmtReviewBytes(b uint64) string {
	if b == 0 {
		return "0 B"
	}
	gib := float64(b) / float64(giB)
	if gib < 1.0 {
		return fmt.Sprintf("%.0f MiB", float64(b)/float64(miB))
	}
	return fmt.Sprintf("%.1f GiB", gib)
}
