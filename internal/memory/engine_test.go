package memory

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"romy/internal/config"
)

type stubModelRunner struct {
	enrichReply string
	curateReply string
	calls       []string
}

func (s *stubModelRunner) RunRolePrompt(_ context.Context, capabilityID, _, _ string, _ int) (ModelCallResult, error) {
	s.calls = append(s.calls, capabilityID)
	if capabilityID == "context.enrich" && s.enrichReply != "" {
		return ModelCallResult{BackendID: "ollama-gpu", Model: "qwen2.5:1.5b", Content: s.enrichReply}, nil
	}
	if capabilityID == "context.curate" && s.curateReply != "" {
		return ModelCallResult{BackendID: "ollama-cpu", Model: "qwen2.5:0.5b", Content: s.curateReply}, nil
	}
	return ModelCallResult{}, os.ErrNotExist
}

func makeSamplePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8((x * 3) % 255), G: uint8((y * 5) % 255), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFiveLayerEngineEndToEnd(t *testing.T) {
	root := t.TempDir()
	warmDir := filepath.Join(root, "warm")
	knowDir := filepath.Join(root, "knowledge")
	deepDir := filepath.Join(root, "deep")

	policy := config.DefaultMemoryTierSettings()
	policy.WarmRetentionDays = 30
	policy.IdleConsolidateSeconds = 10
	policy.MaxSizeMB = 64

	eng, err := OpenEngine(Options{
		WarmDir:      warmDir,
		KnowledgeDir: knowDir,
		DeepDir:      deepDir,
		Policy:       policy,
	})
	if err != nil {
		t.Fatalf("OpenEngine failed: %v", err)
	}
	defer eng.Close()

	// 1. Verify all 5 layers report cleanly in Status.
	st := eng.Status(context.Background())
	if !st.Ready || len(st.Layers) != 5 {
		t.Fatalf("expected ready engine with 5 layers, got ready=%v layers=%d", st.Ready, len(st.Layers))
	}

	// 2. Create record + verify deduplication & non-destructive revisions.
	created, existed, err := eng.CreateRecord(CreateRecordInput{
		Kind:       KindFact,
		Title:      "Gentoo ZN2 GPU",
		Content:    "Host ZN2 runs an NVIDIA RTX 4060 8 GiB alongside a Ryzen 9 9950X.",
		Tags:       []string{"gentoo", "zn2", "hardware"},
		Importance: 0.8,
		StageHot:   true,
	})
	if err != nil || existed {
		t.Fatalf("CreateRecord failed: err=%v existed=%v", err, existed)
	}
	if !created.Record.HotCached {
		t.Fatalf("expected newly staged record to be hot-cached")
	}

	// Duplicate insert must deduplicate and increment reuse_count.
	dup, existed, err := eng.CreateRecord(CreateRecordInput{
		Kind:    KindFact,
		Title:   "Gentoo ZN2 GPU duplicate",
		Content: "Host ZN2 runs an NVIDIA RTX 4060 8 GiB alongside a Ryzen 9 9950X.",
	})
	if err != nil || !existed || dup.Record.ID != created.Record.ID || dup.Record.ReuseCount < 1 {
		t.Fatalf("expected deduplication with reuse increment, got existed=%v id=%s reuse=%d err=%v", existed, dup.Record.ID, dup.Record.ReuseCount, err)
	}

	// Apply non-destructive correction + alternative; RawContent must remain untouched!
	corr := "Host ZN2 runs an NVIDIA RTX 4060 8 GiB, AMD Radeon iGPU, and Ryzen 9 9950X with 64 GiB RAM."
	alt := "Some benchmarks report 62 GiB usable RAM after iGPU carveout."
	updated, err := eng.UpdateRecord(created.Record.ID, UpdateRecordInput{
		CorrectionText: &corr,
		Alternative:    &alt,
		Rationale:      "Verified on live hardware",
	})
	if err != nil {
		t.Fatalf("UpdateRecord failed: %v", err)
	}
	if updated.Record.RawContent != "Host ZN2 runs an NVIDIA RTX 4060 8 GiB alongside a Ryzen 9 9950X." {
		t.Fatalf("raw_content was overwritten! got %q", updated.Record.RawContent)
	}
	if updated.Record.Content != corr {
		t.Fatalf("expected corrected content, got %q", updated.Record.Content)
	}
	if len(updated.Revisions) != 2 {
		t.Fatalf("expected 2 traceable revisions (correction + alternative), got %d", len(updated.Revisions))
	}

	// 3. Modality-preserving media storage (WebP + original + metadata).
	pngBytes := makeSamplePNG(t, 320, 200)
	imgRec, err := eng.CaptureGeneratedImage(
		"sess-1",
		"wooden boat on a calm mountain lake at sunset",
		"blurry",
		"sdxl-base.safetensors",
		4242,
		"lake_boat.png",
		"image/png",
		base64.StdEncoding.EncodeToString(pngBytes),
	)
	if err != nil {
		t.Fatalf("CaptureGeneratedImage failed: %v", err)
	}
	if imgRec.Record.Media == nil {
		t.Fatal("expected MediaAsset attached to captured image record")
	}
	if imgRec.Record.Media.Width != 320 || imgRec.Record.Media.Height != 200 {
		t.Fatalf("expected 320x200 dimensions, got %dx%d", imgRec.Record.Media.Width, imgRec.Record.Media.Height)
	}
	if imgRec.Record.Media.OriginalBytes != int64(len(pngBytes)) {
		t.Fatalf("expected original PNG bytes preserved, got %d vs %d", imgRec.Record.Media.OriginalBytes, len(pngBytes))
	}
	// Verify WebP representation and original readback.
	webpData, webpMime, _, err := eng.ReadMediaBytes(imgRec.Record.Media.ID, "webp")
	if err != nil || len(webpData) == 0 {
		t.Fatalf("ReadMediaBytes(webp) failed: err=%v len=%d", err, len(webpData))
	}
	if imgRec.Record.Media.WebPStatus == "converted" && webpMime != "image/webp" {
		t.Fatalf("expected image/webp mime when converted, got %q", webpMime)
	}
	origData, origMime, _, err := eng.ReadMediaBytes(imgRec.Record.Media.ID, "original")
	if err != nil || origMime != "image/png" || !bytes.Equal(origData, pngBytes) {
		t.Fatalf("ReadMediaBytes(original) mismatch: mime=%q err=%v", origMime, err)
	}

	// 4. Demote unpinned record to Deep HDD, verify archive integrity, then verify
	// automatic promotion back to Warm + Hot when recalled!
	deepTarget, _, err := eng.CreateRecord(CreateRecordInput{
		Kind:       KindExperience,
		Title:      "Old Portage Build Note",
		Content:    "Compiled custom Gentoo kernel with tmpfs working-memory support.",
		Tags:       []string{"gentoo", "kernel", "tmpfs"},
		Importance: 0.4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.DemoteRecordToDeep(deepTarget.Record.ID); err != nil {
		t.Fatalf("DemoteRecordToDeep failed: %v", err)
	}
	afterDemote, found, err := eng.GetRecord(deepTarget.Record.ID)
	if err != nil || !found || afterDemote.Record.Tier != TierDeep || afterDemote.Record.ArchivedPath == "" {
		t.Fatalf("expected deep tier with archived_path, got %+v", afterDemote.Record)
	}
	if _, err := os.Stat(afterDemote.Record.ArchivedPath); err != nil {
		t.Fatalf("expected verified archive file on deep tier: %v", err)
	}

	// Recall matching the demoted record should automatically promote it back to Warm + Hot!
	recall := eng.Recall(context.Background(), "Gentoo kernel tmpfs working-memory", "sess-2", 5)
	if len(recall.Hits) == 0 {
		t.Fatalf("expected Recall to find demoted record")
	}
	promotedFound := false
	for _, h := range recall.Hits {
		if h.ID == deepTarget.Record.ID && h.Promoted {
			promotedFound = true
		}
	}
	if !promotedFound {
		t.Fatalf("expected demoted record %s to be marked promoted in Recall hits: %+v", deepTarget.Record.ID, recall.Hits)
	}
	afterPromote, _, _ := eng.GetRecord(deepTarget.Record.ID)
	if afterPromote.Record.Tier != TierWarm || !afterPromote.Record.HotCached {
		t.Fatalf("expected promoted record back in warm+hot tier, got tier=%s hot=%v", afterPromote.Record.Tier, afterPromote.Record.HotCached)
	}

	// 5. romy-know immutable versioning & citations.
	doc1, changed, err := eng.Know().Ingest(KnowledgeIngestInput{
		Collection: "architecture",
		Title:      "Romy Storage Spec",
		Content:    "Romy uses /etc/romycore.conf and /etc/romycore.d/*.conf in strict lexical order.",
		SourceRef:  "docs/installer-and-config-architecture.md",
		Tags:       []string{"config", "storage"},
	})
	if err != nil || !changed || doc1.CurrentVersion != 1 {
		t.Fatalf("expected v1 knowledge ingest, got ver=%d changed=%v err=%v", doc1.CurrentVersion, changed, err)
	}
	// Identical re-ingest must be an idempotent no-op.
	docSame, changed, err := eng.Know().Ingest(KnowledgeIngestInput{
		Collection: "architecture",
		Title:      "Romy Storage Spec",
		Content:    "Romy uses /etc/romycore.conf and /etc/romycore.d/*.conf in strict lexical order.",
		SourceRef:  "docs/installer-and-config-architecture.md",
	})
	if err != nil || changed || docSame.CurrentVersion != 1 {
		t.Fatalf("expected idempotent re-ingest, got ver=%d changed=%v err=%v", docSame.CurrentVersion, changed, err)
	}
	// Updated content creates immutable v2 while preserving v1!
	doc2, changed, err := eng.Know().Ingest(KnowledgeIngestInput{
		Collection: "architecture",
		Title:      "Romy Storage Spec",
		Content:    "Romy uses /etc/romycore.conf and /etc/romycore.d/*.conf with tmpfs working memory.",
		SourceRef:  "docs/installer-and-config-architecture.md",
		ChangeNote: "Added tmpfs note",
	})
	if err != nil || !changed || doc2.CurrentVersion != 2 || len(doc2.Versions) != 2 {
		t.Fatalf("expected v2 with 2 immutable versions, got ver=%d versions=%d changed=%v err=%v", doc2.CurrentVersion, len(doc2.Versions), changed, err)
	}
	kHits, err := eng.Know().Search(context.Background(), "romycore.conf lexical", "architecture", 5)
	if err != nil || len(kHits) == 0 || !strings.Contains(kHits[0].Citation, "v2") {
		t.Fatalf("expected grounded v2 citation from romy-know search, got hits=%+v err=%v", kHits, err)
	}
}

func TestTwoRoleModelDrivenEnrichmentAndCuration(t *testing.T) {
	root := t.TempDir()
	runner := &stubModelRunner{
		enrichReply: "- User prefers dark minimalist Linux UIs and Gentoo packaging [memory:pref]",
		curateReply: `{
			"session_summary": "Captured UI preference and a tentative hardware rumor",
			"candidates": [
				{
					"action": "new",
					"kind": "preference",
					"title": "Minimalist Everyday UI",
					"content": "Owner prefers clean Everyday Mode by default with Expert Mode tucked away.",
					"tags": ["ui", "everyday-mode"],
					"confidence": 0.94,
					"importance": 0.9,
					"promote_knowledge": true,
					"knowledge_collection": "preferences",
					"rationale": "Explicitly stated design rule"
				},
				{
					"action": "tentative",
					"kind": "fact",
					"title": "Possible Future Second GPU",
					"content": "Owner might add a second GPU next year.",
					"tags": ["hardware"],
					"confidence": 0.45,
					"importance": 0.4,
					"rationale": "Speculative remark"
				}
			]
		}`,
	}

	eng, err := OpenEngine(Options{
		WarmDir:      filepath.Join(root, "warm"),
		KnowledgeDir: filepath.Join(root, "kb"),
		Policy:       config.DefaultMemoryTierSettings(),
		Runner:       runner,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	// Record live session turns in Layer 1 and trigger idle consolidation.
	eng.RecordTurn("sess-ux", "user", "Always keep Everyday Mode super clean and hide Expert diagnostics by default.", "")
	eng.RecordTurn("sess-ux", "assistant", "Got it — Everyday Mode stays simple while Expert Mode holds deep diagnostics.", "")

	future := time.Now().UTC().Add(5 * time.Minute)
	rep, err := eng.ConsolidateIdleSessions(context.Background(), future)
	if err != nil {
		t.Fatalf("ConsolidateIdleSessions failed: %v", err)
	}
	if !rep.UsedLLM || rep.RecordsCreated != 1 || rep.KnowledgePromoted != 1 || rep.PendingReview != 1 {
		t.Fatalf("unexpected consolidation report: %+v", rep)
	}

	// Verify tentative item was held for review rather than auto-committed!
	queue, err := eng.ListCurationQueue(QueueNeedsReview, 10)
	if err != nil || len(queue) != 1 {
		t.Fatalf("expected 1 needs_review job in curation queue, got %d (err=%v)", len(queue), err)
	}
	// Approve it explicitly and confirm it commits cleanly.
	reviewed, committed, err := eng.ReviewCurationJob(queue[0].ID, "approve")
	if err != nil || committed != 1 || reviewed.Status != QueueCompleted {
		t.Fatalf("ReviewCurationJob approve failed: status=%s committed=%d err=%v", reviewed.Status, committed, err)
	}

	// Now test Role 1 (active LLM enrichment) on Recall.
	recall := eng.Recall(context.Background(), "Everyday Mode UI preferences", "sess-next", 5)
	if !recall.EnrichedByLLM || recall.ModelUsed != "qwen2.5:1.5b" || !strings.Contains(recall.ContextBlock, "<romy_context>") {
		t.Fatalf("expected LLM-enriched recall context block, got %+v", recall)
	}
}

func TestTopicKnowledgeBaseBuilderAndFolderImport(t *testing.T) {
	root := t.TempDir()
	eng, err := OpenEngine(Options{
		WarmDir:      filepath.Join(root, "warm"),
		KnowledgeDir: filepath.Join(root, "kb"),
		Policy:       config.DefaultMemoryTierSettings(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	// Create a curated Topic Knowledge Base.
	col, err := eng.Know().UpsertCollection(KnowledgeCollectionInput{
		Name:        "Gentoo Kernel Tuning",
		Description: "Kernel flags, tmpfs, and Portage tuning notes",
		Tags:        []string{"gentoo", "linux"},
	})
	if err != nil || col.Name != "gentoo-kernel-tuning" || !col.Enabled {
		t.Fatalf("UpsertCollection failed: col=%+v err=%v", col, err)
	}

	// Prepare a topic folder and batch-import it.
	topicDir := filepath.Join(root, "topic-notes")
	if err := os.MkdirAll(topicDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(topicDir, "tmpfs.md"), []byte("Configure /run/romycore/working-memory as a 4 GiB tmpfs mount for zero SSD wear."), 0o644)
	_ = os.WriteFile(filepath.Join(topicDir, "portage.txt"), []byte("Use pkgcheck scan before pushing any ebuild updates to romycore."), 0o644)

	rep, err := eng.Know().IngestFolder(KnowledgeFolderIngestInput{
		Collection: col.Name,
		FolderPath: topicDir,
		Recursive:  true,
		Tags:       []string{"zn2"},
	})
	if err != nil || rep.Added != 2 || rep.Unchanged != 0 {
		t.Fatalf("IngestFolder first run failed: rep=%+v err=%v", rep, err)
	}
	// Re-importing unchanged folder must be 100% idempotent.
	rep2, err := eng.Know().IngestFolder(KnowledgeFolderIngestInput{
		Collection: col.Name,
		FolderPath: topicDir,
		Recursive:  true,
	})
	if err != nil || rep2.Added != 0 || rep2.Unchanged != 2 {
		t.Fatalf("IngestFolder idempotent re-run failed: rep=%+v err=%v", rep2, err)
	}

	// Disable the collection and confirm automatic all-KB search skips it,
	// while explicit topic search still finds it!
	disabled := false
	if _, err := eng.Know().UpsertCollection(KnowledgeCollectionInput{Name: col.Name, Enabled: &disabled}); err != nil {
		t.Fatal(err)
	}
	allHits, err := eng.Know().Search(context.Background(), "pkgcheck ebuild", "", 5)
	if err != nil || len(allHits) != 0 {
		t.Fatalf("expected disabled collection excluded from auto-search, got %+v", allHits)
	}
	focusedHits, err := eng.Know().Search(context.Background(), "pkgcheck ebuild", col.Name, 5)
	if err != nil || len(focusedHits) == 0 {
		t.Fatalf("expected focused topic search to find document in %s", col.Name)
	}

	// Edit document -> creates immutable v2!
	docs, _ := eng.Know().ListDocuments(col.Name, 10)
	if len(docs) != 2 {
		t.Fatalf("expected 2 docs in %s, got %d", col.Name, len(docs))
	}
	newContent := "Use pkgcheck scan and verify thick Manifest hashes before pushing to romycore."
	updated, err := eng.Know().UpdateDocument(docs[0].ID, KnowledgeDocumentUpdateInput{
		Content:    &newContent,
		ChangeNote: "Added thick Manifest rule",
	})
	if err != nil || updated.CurrentVersion != 2 || len(updated.Versions) != 2 {
		t.Fatalf("UpdateDocument immutable v2 failed: doc=%+v err=%v", updated, err)
	}
}

func TestLspciKnowledgeRetrievalFindsPCIeWirelessAdapterFirst(t *testing.T) {
	root := t.TempDir()
	eng, err := OpenEngine(Options{
		WarmDir:      filepath.Join(root, "warm"),
		KnowledgeDir: filepath.Join(root, "kb"),
		Policy:       config.DefaultMemoryTierSettings(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	hardwareNote := `PCIE
00:00.0 Host bridge: Advanced Micro Devices, Inc. [AMD] Raphael/Granite Ridge Root Complex
00:00.2 IOMMU: Advanced Micro Devices, Inc. [AMD] Raphael/Granite Ridge IOMMU
01:00.0 VGA compatible controller: NVIDIA Corporation AD107 [GeForce RTX 4060] (rev a1)
01:00.1 Audio device: NVIDIA Corporation AD107 High Definition Audio Controller (rev a1)
02:00.0 Non-Volatile memory controller: Micron/Crucial Technology P5 Plus NVMe PCIe SSD
04:05.0 PCI bridge: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset PCIe Switch Downstream Port (rev 01)
04:06.0 PCI bridge: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset PCIe Switch Downstream Port (rev 01)
04:07.0 PCI bridge: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset PCIe Switch Downstream Port (rev 01)
04:08.0 PCI bridge: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset PCIe Switch Downstream Port (rev 01)
05:00.0 Non-Volatile memory controller: Micron/Crucial Technology P310 M.2 2230/2280 NVMe PCIe SSD (DRAM-less) (rev 01)
06:00.0 Ethernet controller: Realtek Semiconductor Co., Ltd. RTL8125 2.5GbE Controller (rev 05)
0a:00.0 PCI bridge: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset PCIe Switch Upstream Port (rev 01)
0b:00.0 PCI bridge: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset PCIe Switch Downstream Port (rev 01)
0b:07.0 PCI bridge: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset PCIe Switch Downstream Port (rev 01)
0b:08.0 PCI bridge: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset PCIe Switch Downstream Port (rev 01)
0b:0c.0 PCI bridge: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset PCIe Switch Downstream Port (rev 01)
12:00.0 USB controller: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset USB 3.2 Controller
13:00.0 SATA controller: Advanced Micro Devices, Inc. [AMD] 600 Series Chipset SATA Controller
16:00.0 Network controller: Intel Corporation Wi-Fi 6E(802.11ax) AX210/AX1675* 2x2 [Typhoon Peak] (rev 1a)
17:00.0 VGA compatible controller: Advanced Micro Devices, Inc. [AMD/ATI] Raphael (rev c1)
17:00.1 Audio device: Advanced Micro Devices, Inc. [AMD/ATI] Rembrandt Radeon High Definition Audio Controller

USB
Bus 001 Device 001: ID 1d6b:0002 Linux Foundation 2.0 root hub
Bus 001 Device 002: ID 32c2:0018 HS6209 2.4G Wireless Receiver
Bus 001 Device 003: ID 0db0:0076 Micro Star International MYSTIC LIGHT
Bus 003 Device 002: ID 8087:0032 Intel Corp. AX210 Bluetooth`

	if _, _, err := eng.Know().Ingest(KnowledgeIngestInput{
		Collection: "self",
		Title:      "Hardware ROMY Specs",
		Content:    hardwareNote,
	}); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		"what pcie device is the wireless adapter",
		"tell me what pcie device was teh w ireless dadapter",
	} {
		hits, err := eng.Know().Search(context.Background(), q, "self", 5)
		if err != nil || len(hits) == 0 {
			t.Fatalf("search %q failed: err=%v hits=%+v", q, err, hits)
		}
		if !strings.Contains(hits[0].Excerpt, "16:00.0 Network controller: Intel Corporation Wi-Fi 6E") {
			t.Fatalf("expected #1 hit for %q to contain 16:00.0 Intel Wi-Fi 6E, got:\n%s", q, hits[0].Excerpt)
		}
		if !strings.Contains(hits[0].Excerpt, "PCIE") {
			t.Fatalf("expected #1 hit to retain [Section: PCIE] context, got:\n%s", hits[0].Excerpt)
		}
	}
}

func TestMSP3526PinoutQueryBeatsBoilerplateAndHandlesTypo(t *testing.T) {
	root := t.TempDir()
	eng, err := OpenEngine(Options{
		WarmDir:      filepath.Join(root, "warm"),
		KnowledgeDir: filepath.Join(root, "kb"),
		Policy:       config.DefaultMemoryTierSettings(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	// Ingest vendor SDK boilerplate header with MSP3526 in the path.
	if _, _, err := eng.Know().Ingest(KnowledgeIngestInput{
		Collection: "general",
		Title:      "3.5inch_SPI_Module_ST7796_MSP3525_MSP3526_V1.0/1-Demo/Demo_CH32/CH32F10x_FWLib/CORE/core_cm3",
		SourceType: "reduced:text",
		Content:    "/* Encode the priority for an interrupt with the given priority group __NVIC_PRIO_BITS */\nuint32_t NVIC_EncodePriority(uint32_t a, uint32_t b) { return a + b; }\n",
	}); err != nil {
		t.Fatal(err)
	}
	// Ingest the actual PDF instruction manual containing the pinout table!
	if _, _, err := eng.Know().Ingest(KnowledgeIngestInput{
		Collection: "general",
		Title:      "3.5inch_SPI_Module_ST7796_MSP3525_MSP3526_V1.0/1-Demo/Demo_CH32/3.5inch_SPI_MSP3525_MSP3526_CH32_Demo_Instructions_EN",
		SourceType: "vivid:pdf",
		Content:    "3.5inch SPI Module ST7796 MSP3525 MSP3526 Hardware Connection\nPin 1: VCC (3.3V/5V)\nPin 2: GND\nPin 3: LCD_CS\nPin 4: LCD_RST\nPin 5: LCD_RS/DC\nPin 6: SDI(MOSI)\nPin 7: SCK\nPin 8: LED\nPin 9: SDO(MISO)\n",
	}); err != nil {
		t.Fatal(err)
	}

	hits, err := eng.Know().Search(context.Background(), "hey romy can you give me teh opinout for teh MSP3526 3.5 inch module", "general", 4)
	if err != nil || len(hits) == 0 {
		t.Fatalf("search failed: err=%v hits=%+v", err, hits)
	}
	if !strings.Contains(hits[0].Title, "Demo_Instructions_EN") || !strings.Contains(hits[0].Excerpt, "LCD_CS") {
		t.Fatalf("expected #1 hit to be the MSP3526 Demo Instructions pinout, got title=%q excerpt=%q", hits[0].Title, hits[0].Excerpt)
	}
}

func TestNumberedSectionHeadingKeeps14PinTableInOneChunkAndGentooPackageUseRecall(t *testing.T) {
	root := t.TempDir()
	eng, err := OpenEngine(Options{
		WarmDir:      filepath.Join(root, "warm"),
		KnowledgeDir: filepath.Join(root, "kb"),
		Policy:       config.DefaultMemoryTierSettings(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	manual := strings.Repeat("Introductory directory packaging notes line.\n", 22) + `
2. Interface Description
Number   Module Pin     Pin Function Description
1        VCC            LCD power positive
2        GND            LCD Power ground
3        LCD_CS         LCD selection control signal
4        LCD_RST        LCD reset control signal
5        LCD_RS         LCD command/data selection
6        SDI(MOSI)      SPI write data signal
7        SCK            SPI clock signal
8        LED            LCD backlight control
9        SDO(MISO)      SPI read data signal
10       CTP_SCL        Capacitive touch I2C clock
11       CTP_RST        Capacitive touch reset
12       CTP_SDA        Capacitive touch I2C data
13       CTP_INT        Capacitive touch interrupt
14       SD_CS          SD card chip select
`
	if _, _, err := eng.Know().Ingest(KnowledgeIngestInput{
		Collection: "general",
		Title:      "3.5inch_SPI_Module_MSP3525_MSP3526_User_Manual_EN",
		SourceType: "vivid:pdf",
		Content:    manual,
	}); err != nil {
		t.Fatal(err)
	}

	hits, err := eng.Know().Search(context.Background(), "MSP3526 pinout", "general", 3)
	if err != nil || len(hits) == 0 {
		t.Fatalf("MSP3526 search failed: err=%v hits=%+v", err, hits)
	}
	if !strings.Contains(hits[0].Excerpt, "1 | VCC") || !strings.Contains(hits[0].Excerpt, "14 | SD_CS") {
		t.Fatalf("expected all 14 pins in a single chunk excerpt, got:\n%s", hits[0].Excerpt)
	}

	// Gentoo per-package USE flag retrieval with typo "getnoo-kernel".
	if _, _, err := eng.Know().Ingest(KnowledgeIngestInput{
		Collection: "gentoo",
		Title:      "gentoo-amd64-handbook-working-with-gentoo",
		Content:    "### Declaring USE flags for individual packages\nTo declare a USE flag for one package rather than globally in make.conf, add an entry under /etc/portage/package.use/ (for example echo \"sys-kernel/gentoo-kernel dist-kernel\" >> /etc/portage/package.use/kernel).\n",
	}); err != nil {
		t.Fatal(err)
	}
	gHits, err := eng.Know().Search(context.Background(), "can you tell me teh correct way to add a use flag cahnge to getnoo-kernel", "", 3)
	if err != nil || len(gHits) == 0 {
		t.Fatalf("Gentoo search failed: err=%v hits=%+v", err, gHits)
	}
	if !strings.Contains(gHits[0].Excerpt, "/etc/portage/package.use") {
		t.Fatalf("expected #1 Gentoo hit to mention /etc/portage/package.use, got:\n%s", gHits[0].Excerpt)
	}

	// Unrelated live world query ("time in Ireland and weather") must NOT recall
	// unrelated hardware/timer docs just because they contain "time" or "right".
	if _, _, err := eng.Know().Ingest(KnowledgeIngestInput{
		Collection: "general",
		Title:      "lvgl/docs/overview/timer",
		Content:    "Delete screen on next call of lv_timer_handler, not right now. Pointing to the right side of the board.",
	}); err != nil {
		t.Fatal(err)
	}
	irHits, err := eng.Know().Search(context.Background(), "what is the time in Ireland right now and how is the weather there", "", 4)
	if err != nil {
		t.Fatalf("Ireland search error: %v", err)
	}
	if len(irHits) != 0 {
		t.Fatalf("expected 0 irrelevant KB hits for Ireland weather/time query, got %+v", irHits)
	}

	// Short acronym "USA" must NEVER falsely match "USART" or "usable"!
	if _, _, err := eng.Know().Ingest(KnowledgeIngestInput{
		Collection: "general",
		Title:      "CH32F10x_FWLib/inc/ch32f10x_usart",
		Content:    "#define USART_FLAG_PE 0x0001\nvoid USART_Init(USART_TypeDef* USARTx); // usable serial port",
	}); err != nil {
		t.Fatal(err)
	}
	usaHits, err := eng.Know().Search(context.Background(), "USA, American Football", "", 4)
	if err != nil {
		t.Fatalf("USA search error: %v", err)
	}
	if len(usaHits) != 0 {
		t.Fatalf("expected 0 KB hits for 'USA, American Football' (must not match USART/usable), got %+v", usaHits)
	}
}
