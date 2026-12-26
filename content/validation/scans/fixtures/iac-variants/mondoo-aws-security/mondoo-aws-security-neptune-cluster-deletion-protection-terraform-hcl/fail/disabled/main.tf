resource "aws_neptune_cluster" "example" {
  cluster_identifier                  = "example-cluster"
  engine                              = "neptune"
  storage_encrypted                   = true
  iam_database_authentication_enabled = true
  deletion_protection                 = false
}
