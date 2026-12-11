package capabilities

// Registry is the authoritative list of named Romy functions that may receive
// model assignments. IDs are stable API contracts, not UI labels.
type Capability struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	Description          string   `json:"description"`
	Modalities           []string `json:"modalities"`
	RecommendedProviders []string `json:"recommended_providers,omitempty"`
}

var registry = []Capability{
	{ID: "coach.advise", Name: "Coach (Workload & Pipe Advisor)", Description: "Compact dispatcher model that evaluates live compute pipes, current workloads, and task fit", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama", "llama.cpp"}},
	{ID: "context.enrich", Name: "Context Enrichment (romy-think)", Description: "Active conversational context assembly and relevance refinement alongside the primary model", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama", "llama.cpp"}},
	{ID: "context.curate", Name: "Context Manager & Curation (romy-learn)", Description: "Small background worker model (~0.5B–3B) for backlog cleaning, normalization, deduplication, and relationship extraction", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama", "llama.cpp"}},
	{ID: "conversation.respond", Name: "Conversation", Description: "Interactive text conversation", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama"}},
	{ID: "research.extract", Name: "Research extraction", Description: "Extract and condense source material into research notes", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama"}},
	{ID: "research.synthesize", Name: "Research synthesis", Description: "Synthesize research notes into a final answer", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama"}},
	{ID: "text.proofread", Name: "Proofreading", Description: "Correct spelling, grammar and text while preserving intent", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama"}},
	{ID: "image.intent.classify", Name: "Image intent classification", Description: "Determine whether a request should enter image generation", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama"}},
	{ID: "studio.prompt.cpu", Name: "Studio prompt preparation (CPU slot)", Description: "Legacy Studio CPU model slot retained during migration", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama"}},
	{ID: "studio.prompt.igpu", Name: "Studio prompt preparation (iGPU slot)", Description: "Legacy Studio integrated-GPU model slot retained during migration", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama"}},
	{ID: "studio.prompt.gpu", Name: "Studio prompt preparation (GPU slot)", Description: "Legacy Studio discrete-GPU model slot retained during migration", Modalities: []string{"text"}, RecommendedProviders: []string{"ollama"}},
}

func All() []Capability {
	out := make([]Capability, len(registry))
	for i, c := range registry {
		out[i] = c
		out[i].Modalities = append([]string(nil), c.Modalities...)
		out[i].RecommendedProviders = append([]string(nil), c.RecommendedProviders...)
	}
	return out
}

func Get(id string) (Capability, bool) {
	for _, c := range registry {
		if c.ID == id {
			return c, true
		}
	}
	return Capability{}, false
}
