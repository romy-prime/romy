# Independent local Knowledge Library

## Architectural decision

The knowledge system is a separate, independently installable and independently operable application/service. Romy is a consumer of it, not the owner of its database or ingestion engine. The service must remain useful when Romy is stopped, removed, replaced, or never installed.

The user-facing working name is **Knowledge Library**. The executable, package and final product branding remain provisional until the project identity is chosen.

## Product boundaries

The Knowledge Library owns:

- source definitions and connector configuration;
- document intake, extraction, normalization and versioning;
- deduplication, provenance and source metadata;
- incremental ingestion jobs, scheduling and retry state;
- collections, access policies and retention rules;
- full-text indexes and optional vector indexes;
- retrieval, ranking and citation assembly;
- its own persistent database, managed content store, logs and backups;
- a standalone administration interface and CLI/API.

Romy owns its own creative projects, media jobs, model routing, hardware orchestration and UI. It connects to the Knowledge Library through a documented versioned API. Romy may display library search, source status and ingestion activity in its own interface, but it must not reach into the library's database or directly manipulate its files.

Other local AI applications, scripts and services use the same public API. A standard MCP adapter may be supplied as an optional client interface, but MCP is not the canonical storage or service contract.

## Service interfaces

The service should provide:

- a versioned local HTTP API for collection, source, document, ingestion-job and search operations;
- a CLI for import, status, diagnostics, export and administration;
- a standalone web administration interface;
- optional MCP tools/resources for compatible AI clients;
- documented read-only and write-capable client permissions.

Bind to loopback by default. Network access must be explicitly enabled and protected with authentication and per-client permissions. Do not expose an unauthenticated writable library on a LAN.

Romy's integration is an API client. If the Knowledge Library is unavailable, Romy's non-knowledge features continue to work and knowledge-dependent operations report the service as unavailable instead of silently substituting a different store.

## Knowledge data model

Use stable IDs and explicit relationships for:

- **Library** — one service installation and its storage/security boundary.
- **Collection** — a named, independently searchable body of knowledge.
- **Source** — the origin and connector configuration (directory, individual file, URL/domain, feed, API export or manual import).
- **Document** — a logical item such as a PDF, web page, manual or text file.
- **Document version** — an immutable captured revision with source metadata and content hash.
- **Extracted representation** — normalized text, page/section boundaries, tables and extraction metadata.
- **Chunk** — a retrieval unit linked to its document version and precise page/section/URL location.
- **Index record** — full-text terms and optional embedding references.
- **Ingestion job** — durable status, stage, progress, retry information, warnings and errors.
- **Citation** — a stable reference back to the captured document version and its location.

Original files and captured source material must remain distinguishable from extracted text, AI-generated summaries and embeddings. Derived summaries are not authoritative source content. Every answer returned by retrieval should be able to identify its supporting source locations.

## Ingestion design

Do not recreate the old one-shot batch-ingest approach. Ingestion is incremental, resumable and source-aware.

### Initial source connectors

1. Local files and directories, including PDFs and common office/text formats.
2. Explicit individual web pages and user-approved site/domain scopes.
3. Feed and export connectors where they provide a stable supported interface.
4. A manual import path for archives and externally prepared document sets.

The existing `~/InGest` directory is a migration candidate for the default **Document intake** watch/import location. Preserve it; do not rename or move it automatically. The Knowledge Library, not Romy, owns the intake queue after migration.

### Polite and controlled acquisition

- Require an explicit source scope and show what will be fetched before a site crawl begins.
- Respect robots directives, published access restrictions, terms and applicable rate limits.
- Do not disguise automation, evade access controls, bypass authentication or defeat anti-bot protections.
- Use per-host concurrency limits, configurable request spacing, bounded crawl depth and page/byte budgets.
- Cache responses and use ETag/Last-Modified when available; avoid refetching unchanged content.
- Use exponential backoff for transient errors and stop retrying permanent failures until the source changes or the user intervenes.
- Maintain a clear acquisition log with URL, time, response status, size and decision to fetch/skip.
- Allow pause, resume, schedule, cancel and remove-source operations.

For local directories, use filesystem notifications where reliable plus periodic reconciliation. Hash content to detect actual changes. Do not reprocess unchanged documents. A changed file creates a new immutable version; it must not silently overwrite the only retained copy of an earlier version.

### Document processing

Processing stages are separate and observable: detect type, extract, normalize, preserve page/section boundaries, identify metadata, deduplicate, chunk, index and validate. Parser/OCR engines are adapters selected by capability and file type. OCR is optional and must be clearly identified as a potentially expensive stage. Failed extraction must preserve the source and a useful error; it must not create empty successful records.

## Retrieval design

Start with local full-text retrieval so the library remains useful without an embedding model or GPU. Add optional semantic retrieval through pluggable embedding providers, including local providers such as Ollama. Do not make one model vendor or one vector database mandatory.

Support hybrid retrieval (lexical plus vector where configured), metadata/collection filters, optional reranking, and source-grounded citations. The API should return excerpts, relevance information and exact source locations, not just untraceable generated summaries.

The service stores knowledge; it does not fine-tune or silently modify a consumer's model. Applications decide how retrieved context is supplied to their models.

## Storage and portability

The Knowledge Library owns its data root and asks the user to choose it during first-run setup. The user's fast SSD is a sensible location for indexes, databases and actively accessed knowledge, but the path and capacity are discovered and configured per installation. No developer-specific path is hardcoded.

The service must provide consistent backup and export/import. A portable export includes the versioned metadata, captured source files where retained, extracted content, provenance and enough information to rebuild indexes. Embeddings may be included or regenerated. Restores must be verifiable.

The optional long-term asset archive in Romy remains a separate storage role. It is not automatically the Knowledge Library's source archive. Knowledge storage and creative asset staging/retention must not be conflated.

## Models and credentials

The library is model-agnostic. Embedding and reranking providers are optional, independently configured adapters. A provider outage must not make existing full-text search unavailable.

Credentials belong in a provider-neutral secret-store abstraction, preferably backed by the operating system's credential/keyring service where available, with an explicitly designed encrypted local fallback. Hide.me is one existing integration candidate, not the assumed credential-store provider or architecture. Secrets must not be written to ordinary configuration files or logs.

## Jobs and Romy integration

The Knowledge Library owns durable ingestion jobs because ingestion must continue independently of Romy. It exposes job status, progress, logs, pause/resume/cancel operations and stable job IDs through its API.

Romy's unified Jobs view can surface those external jobs as linked/externally managed jobs, showing their progress and opening the Knowledge Library's details. Romy should not run a competing ingestion queue or directly change ingestion state in the library database.

## Gentoo packaging

Package the Knowledge Library independently, with its own ebuild, service integration, user/data directory policy, runtime dependencies and optional `IUSE` features. It must be possible to install, upgrade, run, back up and remove it without installing Romy.

Romy's Knowledge integration is optional. The Romy ebuild may offer an optional dependency on the Knowledge Library package, but Romy must also be able to connect to an already-running installation or to a service on another trusted local machine. The Knowledge Library must never be installed as an unavoidable dependency of the Romy core.

## Delivery phases

1. Define portable schema, source/version/provenance model and API contract.
2. Implement a standalone service, CLI, SQLite-backed metadata store and local full-text search.
3. Implement local folder/PDF intake with hashing, incremental processing and resumable jobs.
4. Implement web acquisition with explicit scope, caching, politeness controls and audit history.
5. Add optional embeddings and hybrid retrieval adapters.
6. Add standalone administration UI, backup/export and credential storage.
7. Integrate Romy as an API client and surface external ingestion jobs in its unified Jobs view.
8. Package independently for Gentoo and test use by at least one non-Romy client.

## Acceptance criteria

- The Knowledge Library starts and operates with no Romy installation.
- At least two independent clients can query the same collections without sharing a database.
- Re-running ingestion over unchanged local files causes no unnecessary re-extraction/re-indexing.
- Changed documents create traceable new versions; deleted/moved sources follow explicit retention policy.
- Search works without an embedding model; optional semantic search can be enabled later.
- Retrieved excerpts have precise source/page/section citations.
- Web acquisition is bounded, transparent, rate-limited and resumable.
- Ingestion survives service restarts without losing job state.
- A backup can be restored and searched on a separate installation.
- Romy can be removed while the Knowledge Library and its data remain intact.
