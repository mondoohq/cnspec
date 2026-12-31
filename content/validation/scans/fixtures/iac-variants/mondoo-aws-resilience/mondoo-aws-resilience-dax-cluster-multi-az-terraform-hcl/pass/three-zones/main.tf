resource "aws_dax_cluster" "example" {
  cluster_name                     = "orders"
  iam_role_arn                     = aws_iam_role.dax.arn
  node_type                        = "dax.t3.small"
  replication_factor               = 3
  availability_zones               = ["eu-central-1a", "eu-central-1b", "eu-central-1c"]
  cluster_endpoint_encryption_type = "TLS"

  server_side_encryption {
    enabled = true
  }
}
