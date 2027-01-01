-- Copyright Mondoo, Inc. 2024, 2027
-- SPDX-License-Identifier: BUSL-1.1

-- Metadata operations
-- name: InsertMetadata :exec
INSERT INTO metadata (key, value) VALUES (?, ?);

-- name: GetMetadata :many
SELECT key, value FROM metadata;

-- name: GetMetadataByKey :one
SELECT value FROM metadata WHERE key = ?;

-- Scores operations
-- name: InsertScore :exec
INSERT OR REPLACE INTO scores (
    qr_id, risk_score, type, value, weight, message, risk_factors, sources, checksum
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetScore :one
SELECT qr_id, risk_score, type, value, weight, message, risk_factors, sources
FROM scores WHERE qr_id = ?;

-- name: StreamScores :many
SELECT qr_id, risk_score, type, value, weight, message, risk_factors, sources
FROM scores ORDER BY qr_id;

-- Data operations
-- name: InsertData :exec
INSERT OR REPLACE INTO data (code_id, data, checksum) VALUES (?, ?, ?);

-- name: GetData :one
SELECT data FROM data WHERE code_id = ?;

-- name: StreamData :many
SELECT code_id, data FROM data ORDER BY code_id;

-- Risk factor operations
-- name: InsertRiskFactor :exec
INSERT OR REPLACE INTO scored_risk_factors (mrn, risk, is_toxic, is_detected, checksum)
VALUES (?, ?, ?, ?, ?);

-- name: GetRiskFactor :one
SELECT mrn, risk, is_toxic, is_detected
FROM scored_risk_factors WHERE mrn = ?;

-- name: StreamRiskFactors :many
SELECT mrn, risk, is_toxic, is_detected
FROM scored_risk_factors ORDER BY mrn;

-- Resource operations
-- name: InsertResource :exec
INSERT OR REPLACE INTO resources (name, id, data, checksum) VALUES (?, ?, ?, ?);

-- name: GetResource :one
SELECT data FROM resources WHERE name = ? AND id = ?;

-- name: StreamResources :many
SELECT name, id, data FROM resources ORDER BY name, id;

-- Asset operations (optional table, announced by its presence;
-- schema_version stays 1.0 - see SchemaVersion in scan_data_store.go)
-- name: InsertAsset :exec
INSERT OR REPLACE INTO asset (id, data) VALUES (0, ?);

-- name: GetAsset :one
SELECT data FROM asset WHERE id = 0;

-- Asset filter code_id operations (optional table, announced by its
-- presence; schema_version stays 1.0 - see SchemaVersion)
-- name: InsertAssetFilter :exec
INSERT OR REPLACE INTO asset_filters (code_id) VALUES (?);

-- name: StreamAssetFilters :many
SELECT code_id FROM asset_filters ORDER BY code_id;

-- Finding operations (optional tables, announced by their presence;
-- schema_version stays 1.0 - see SchemaVersion)
-- name: InsertFinding :exec
INSERT OR IGNORE INTO findings (source, kind, id, data, checksum) VALUES (?, ?, ?, ?, ?);

-- Findings are read with a row cursor (StreamFindings in
-- scan_data_store.go), not a generated :many query, which would load every
-- document of the scan into one slice.

-- A source written twice for one kind in one scan stays complete only if every write
-- said complete: an earlier "incomplete" is never overwritten. The caller
-- passes the checksum of the merged value (it reads the row first with
-- GetFindingSourceComplete in the same transaction).
-- name: UpsertFindingSource :exec
INSERT INTO finding_sources (source, kind, complete, checksum) VALUES (?, ?, ?, ?)
ON CONFLICT(source, kind) DO UPDATE SET
    complete = finding_sources.complete AND excluded.complete,
    checksum = excluded.checksum;

-- name: GetFindingSourceComplete :one
SELECT complete FROM finding_sources WHERE source = ? AND kind = ?;

-- name: StreamFindingSources :many
SELECT source, kind, complete FROM finding_sources ORDER BY source, kind;
