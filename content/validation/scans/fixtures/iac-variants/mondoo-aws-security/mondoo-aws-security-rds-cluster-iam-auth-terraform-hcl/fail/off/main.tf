resource "aws_rds_cluster" "example" {
  cluster_identifier                  = "example"
  engine                              = "aurora-postgresql"
  master_username                     = "dbowner"
  iam_database_authentication_enabled = false
  manage_master_user_password         = true
  storage_encrypted                   = true
  skip_final_snapshot                 = true
}
