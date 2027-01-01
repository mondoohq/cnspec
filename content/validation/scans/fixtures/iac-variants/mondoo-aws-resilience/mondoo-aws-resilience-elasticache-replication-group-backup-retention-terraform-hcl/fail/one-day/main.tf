resource "aws_elasticache_replication_group" "example" {
  replication_group_id       = "example"
  description                = "Example cache"
  engine                     = "valkey"
  node_type                  = "cache.t4g.small"
  num_cache_clusters         = 2
  transit_encryption_enabled = true
  snapshot_retention_limit   = 1
}
