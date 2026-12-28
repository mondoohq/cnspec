-- Copyright Mondoo, Inc. 2024, 2026
-- SPDX-License-Identifier: BUSL-1.1

-- SQLite schema for cnspec policy upload files
-- Optimized for fast writes on client side
-- Version: 1.0 - the checksum columns and the asset, asset_filters,
-- findings and finding_sources tables are additive (invisible to readers that don't query them), so the
-- stamped schema_version stays 1.0; see SchemaVersion in
-- scan_data_store.go. Checksum presence is announced by the
-- checksum_algo_version metadata key instead.

-- Metadata table for versioning and asset information
CREATE TABLE metadata (
    key TEXT PRIMARY KEY NOT NULL,
    value TEXT NOT NULL
);

-- Insert schema version and asset information
-- These will be populated by the client:
-- INSERT INTO metadata (key, value) VALUES ('schema_version', '1');
-- INSERT INTO metadata (key, value) VALUES ('asset_mrn', ?);
-- INSERT INTO metadata (key, value) VALUES ('upload_session_id', ?);
-- INSERT INTO metadata (key, value) VALUES ('created_at', ?); -- RFC3339 timestamp

-- Scores table - optimized for bulk inserts with upsert capability
-- qr_id is the primary key for uniqueness and upsert operations
CREATE TABLE scores (
    qr_id TEXT PRIMARY KEY,          -- Score.qr_id (unique identifier)
    risk_score INTEGER NOT NULL,      -- Score.risk_score
    type INTEGER NOT NULL,            -- Score.type
    value INTEGER NOT NULL,           -- Score.value
    weight INTEGER NOT NULL,          -- Score.weight  
    message TEXT,                     -- Score.message
    risk_factors BLOB,               -- protobuf encoded ScoredRiskFactors
    sources BLOB,                    -- protobuf encoded Sources
    checksum INTEGER NOT NULL DEFAULT 0 -- 8-byte row content checksum (uint64 bit pattern)
);

-- Data table - stores LLX results with upsert capability
-- code_id is the primary key for uniqueness and upsert operations
CREATE TABLE data (
    code_id TEXT PRIMARY KEY,        -- llx.Result.CodeID (query checksum, unique identifier)
    data BLOB NOT NULL,              -- protobuf encoded llx.Result
    checksum INTEGER NOT NULL DEFAULT 0 -- 8-byte row content checksum
);

-- ScoredRiskFactor table - stores individual risk factors for scores
-- mrn is the primary key for uniqueness and upsert operations
CREATE TABLE scored_risk_factors (
    mrn TEXT PRIMARY KEY,            -- ScoredRiskFactor.mrn (unique identifier)
    risk REAL NOT NULL,              -- ScoredRiskFactor.risk (float32)
    is_toxic BOOLEAN NOT NULL,       -- ScoredRiskFactor.is_toxic
    is_detected BOOLEAN NOT NULL,    -- ScoredRiskFactor.is_detected
    checksum INTEGER NOT NULL DEFAULT 0 -- 8-byte row content checksum
);

CREATE TABLE resources (
    name TEXT NOT NULL,              -- The resource name
    id TEXT NOT NULL,                -- The resource ID
    data BLOB NOT NULL,              -- protobuf encoded llx.ResourceRecording
    checksum INTEGER NOT NULL DEFAULT 0, -- 8-byte row content checksum
    PRIMARY KEY (name, id)           -- Composite primary key for uniqueness
);

-- Asset table - stores the inventory.Asset proto for the scanned asset.
-- Optional single-row table (id=0), announced by its own presence (the
-- stamped schema_version stays 1.0; see SchemaVersion), to make scan
-- databases self-contained for replay use cases (e.g. cnspec loadtest).
CREATE TABLE asset (
    id INTEGER PRIMARY KEY CHECK (id = 0),
    data BLOB NOT NULL               -- protobuf encoded inventory.Asset
);

-- Asset filter code_ids - one row per filter the scanner passed to
-- ResolveAndUpdateJobs. We store only code_ids, not the full Mquery
-- proto, because the server can re-resolve a filter from its code_id
-- alone (ChecksumAssetFilters skips RefreshAsFilter when no MQL is
-- supplied). Captured on every scan that uses the SQLite datalake.
CREATE TABLE asset_filters (
    code_id TEXT NOT NULL PRIMARY KEY
);

-- Findings and vulnerabilities the scan states, one document per row: data
-- is a protobuf-encoded fex.FindingDocument, which holds either a
-- FindingExchange (kind 'finding') or a VulnerabilityExchange (kind
-- 'vulnerability'). Both kinds share this table; kind is a key column so a
-- reader can select one kind without decoding a document, and so a finding
-- and a vulnerability of one source may carry the same id. Optional table,
-- announced by its presence like asset (the stamped schema_version stays
-- 1.0; see SchemaVersion). A second document with the same key in one scan
-- is ignored (first one wins). A reader skips rows of a kind it does not
-- know.
CREATE TABLE findings (
    source TEXT NOT NULL,            -- the document's source.name (lowercase)
    kind TEXT NOT NULL,              -- 'finding' or 'vulnerability'
    id TEXT NOT NULL,                -- the document's id
    data BLOB NOT NULL,              -- protobuf encoded fex.FindingDocument
    checksum INTEGER NOT NULL DEFAULT 0, -- 8-byte row content checksum
    PRIMARY KEY (source, kind, id)
);

-- Finding sources this scan observed, per kind: a source is listed for a
-- kind when at least one query that states documents of that kind for it
-- ran without error. complete is true when none of those queries errored
-- and every document could be read; only then may an importer close the
-- source's earlier entries of that kind by their absence. Completeness is
-- per kind, so a scan that is complete for a source's findings says nothing
-- about that source's vulnerabilities. A source written more than once for
-- a kind in one scan stays complete only if every write said complete. A
-- source and kind that are not listed were not observed: their earlier
-- entries stay as they are. Optional table, announced by its presence.
CREATE TABLE finding_sources (
    source TEXT NOT NULL,
    kind TEXT NOT NULL,              -- 'finding' or 'vulnerability'
    complete BOOLEAN NOT NULL,
    checksum INTEGER NOT NULL DEFAULT 0, -- 8-byte row content checksum
    PRIMARY KEY (source, kind)
);

-- Primary key indexes are automatically created for scores(qr_id) and data(code_id)
-- No additional indexes needed since we're using the primary keys for lookups

-- Pragma settings for maximum write performance
-- These should be set by the client before writing:
PRAGMA synchronous = OFF;          -- Disable fsync for speed (risk of corruption on crash)
PRAGMA journal_mode = MEMORY;      -- Keep journal in memory
PRAGMA temp_store = MEMORY;        -- Keep temp tables in memory
PRAGMA cache_size = 10000;         -- Large cache for better performance
PRAGMA locking_mode = EXCLUSIVE;   -- Exclusive locking for single writer
