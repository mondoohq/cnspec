resource "aws_elasticache_replication_group" "example" {
  replication_group_id       = "example"
  description                = "session cache"
  engine                     = "valkey"
  node_type                  = "cache.t4g.small"
  num_cache_clusters         = 2
  automatic_failover_enabled = true
  multi_az_enabled           = false
  at_rest_encryption_enabled = true
  transit_encryption_enabled = true
}
