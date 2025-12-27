# Phase 2 plan: production FAISS indexing (documents → chunks → embeddings → index)

This phase turns the current **vector-only** prototype into a production-grade **document indexing pipeline** that produces a loadable FAISS index artifact.

## Scope (what “done” means)

Deliverables:
- A containerized **indexer job** that ingests documents (source code, PDFs, HTML, plain text) and produces an **immutable index artifact**.
- The FAISS service loads and serves that artifact (CPU or GPU, explicitly configured), with safe startup validation and health reporting.
- A stable **ID + metadata contract** so search results can be mapped back to document chunks deterministically.
- Reproducibility: every index build records the exact config + input fingerprints needed to rebuild months later.

Non-goals (explicitly out of scope for this phase):
- Crawling the web at scale (treat HTML pages as inputs; crawling can be a separate system/job).
- Query-time embedding (text→vector) and relevance tuning; the online API remains vector-in.
- Online incremental updates without rebuild (phase 2 is “immutable build → serve”; incremental can come later).

## Target architecture (minimal, explicit, container-first)

```
inputs (files/dirs) ──> indexer job (extract→chunk→embed→build) ──> artifact dir
                                                             ├─ faiss.index
                                                             ├─ meta.sqlite
                                                             └─ build.json

artifact dir mounted read-only ──> faiss service (load→serve) ──HTTP──> server (Go)
```

Principles enforced:
- One source of truth: TOML config for runtime parameters; build metadata captures input fingerprints.
- No silent downshifts: CPU/GPU is explicit; missing GPU in GPU mode is a startup error.
- Immutable artifacts: serving only reads artifacts; rebuilding produces a new directory/version.

## Artifact contract (hard requirement)

Artifact directory layout (single index “release”):
- `faiss.index`: FAISS index serialized via `faiss.write_index` (CPU representation).
- `meta.sqlite`: SQLite DB containing:
  - `documents`: document identity + revision fingerprint
  - `chunks`: chunk text/offsets + document linkage
  - `vectors`: `vector_id` (int64) → `chunk_id` mapping
- `build.json`: build manifest:
  - git commit of this repo
  - full effective TOML config (or a hash + embedded copy)
  - input root(s) + allowlists + per-document fingerprint (sha256)
  - embedding model identifier + version + dimension
  - index params (metric, nlist, nprobe, training sample size)
  - timestamps + wall time + counts (docs/chunks/vectors)

Serving contract:
- FAISS service fails startup if any required artifact file is missing or incompatible (dimension, metric).
- Health endpoint reports `index_loaded`, `index_size`, `build_id` (hash of `build.json`), `is_trained`.

## Data model (IDs and invariants)

IDs:
- `document_id` (string): stable identifier (e.g., `path:...` or `repo@commit:path`), chosen by indexer.
- `document_rev` (string): content fingerprint (sha256 of normalized bytes).
- `chunk_id` (string): stable derivation from (`document_id`, `document_rev`, chunk offsets), deterministic.
- `vector_id` (int64): allocated uniquely (no hashing) and stored in `meta.sqlite`.

Invariants (validated in code and tests):
- `embedding_dimension == index.dimension` (config mismatch is fatal).
- `metric` semantics are consistent:
  - If `metric = IP`, embeddings must be normalized (either enforced or validated).
  - If `metric = L2`, embeddings are not normalized unless explicitly configured.
- `faiss.index.ntotal == count(vectors)`; `vectors.chunk_id` must exist; `chunks.document_id` must exist.

## Config changes (keep knobs few; fail fast)

Extend `config/vsearch.toml` with only what’s necessary:
- `[artifacts]`
  - `dir`: artifact directory path (mounted into `faiss` and `server` containers)
  - `release`: subdir name (or `current`); immutable per build
- `[embedding]`
  - `model`: single model identifier (pinned); determines dimension
  - `batch_size`
  - `device`: `cpu|cuda` (explicit)
- `[index]` (add only)
  - `training_sample_size` (explicit; validated `>= nlist`)

Design rule: config must be sufficient to explain “what index is this?” without reading code.

## Implementation plan (handoff-ready)

### 1) Harden FAISS service for artifact loading
Changes:
- Add `ARTIFACTS_DIR` + `ARTIFACT_RELEASE` resolution from TOML.
- Implement `load_index()`:
  - read `faiss.index` (CPU)
  - if `index.use_gpu=true`, move to GPU (`index_cpu_to_gpu`) and fail if GPU is unavailable
  - load `meta.sqlite` into memory (only the mappings needed for responses)
- Replace in-memory `id_map` with `vector_id` from SQLite and use `add_with_ids` for future extensibility.
- Add a strict compatibility check: dimension/metric must match config and metadata.

Acceptance:
- Starting the service without artifacts fails loudly with actionable error.
- Starting with artifacts succeeds; `/health` reports correct `index_size` and `build_id`.

### 2) Create the indexer job (single image; different command)
Approach:
- Reuse the existing `faiss` image (or a thin sibling Dockerfile) and add an explicit CLI entrypoint:
  - `python -m vsearch_indexer build --config ... --input ... --output ...`
- The job outputs a new artifact directory; it never mutates an existing release.

Acceptance:
- Running the job on a small fixture directory produces `faiss.index`, `meta.sqlite`, `build.json`.
- Re-running with identical inputs is idempotent (identical build ID or identical artifact contents).

### 3) Document extraction (PDF/HTML/code/text) with strict type handling
Rules:
- Default is strict: unknown/binary types are rejected with explicit error and file path.
- Size limits are enforced (configurable once, globally; no per-type surprises).

Extractors (minimal, production-grade choices):
- Text/code: UTF-8 decode with BOM handling; reject likely-binary.
- PDF: use `pdftotext` from a pinned poppler package (deterministic output; version recorded).
- HTML: parse + strip script/style + extract visible text; preserve title + URL if present.

Acceptance:
- Golden tests per extractor (input → extracted text) with stable output.

### 4) Chunking (deterministic, tokenizer-aware)
Requirements:
- Deterministic chunk boundaries (same input + same config → same chunks).
- Tokenizer-aware max length; configurable overlap.
- Chunk metadata includes offsets and a stable `chunk_id`.

Acceptance:
- Unit tests for chunk boundary determinism and max-length enforcement.

### 5) Embedding (single model, pinned, measurable)
Requirements:
- One embedding implementation (no provider matrix).
- Batch + device configuration (explicit CPU/GPU).
- Emit embedding stats (throughput, latency per batch) into `build.json`.

Acceptance:
- Embedding dimension always matches config; mismatch fails before building index.

### 6) Index build (train → add → validate → write)
Algorithm:
- Compute embeddings streamingly; store vectors temporarily (e.g., memmap `.f32` file) to avoid RAM blowups.
- Select training vectors deterministically (first N after stable ordering) where `N = training_sample_size`.
- Train IVF; add all vectors with `add_with_ids`.
- Validate invariants; then write `faiss.index` and `meta.sqlite`.

Acceptance:
- `faiss.read_index` round-trip works; `ntotal` equals vector count.
- End-to-end test: build index from fixture docs; then query through FAISS service returns expected IDs.

### 7) Docker + Compose wiring
Changes:
- Add a named volume or bind mount for artifacts (read-write for indexer job, read-only for FAISS).
- Compose profile or separate compose file for running the indexer job (still container-first).

Acceptance:
- `docker compose ... run indexer ...` builds artifacts, then `docker compose ... up` serves them.

## Quality bar (what to test and measure)

Tests that matter (small but sharp):
- Determinism: same inputs/config → identical `build.json` + identical index checksum.
- Conservation: vector count equals chunk count equals DB rows; no orphan rows.
- Compatibility: service refuses mismatched artifacts/config.
- Minimal performance sanity: indexer streams and does not load all docs/vectors into RAM.

Operational readiness:
- Clear startup errors with remediation.
- Health endpoint includes artifact/build identity.
- Logs are structured; metrics wiring can be added later (but avoid half-wired “maybe metrics”).
