resource "aws_neptune_cluster" "example" {
  cluster_identifier                  = "example"
  storage_encrypted                   = true
  iam_database_authentication_enabled = true
  backup_retention_period             = 35
  skip_final_snapshot                 = true
}
