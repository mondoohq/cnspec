resource "aws_docdb_cluster" "example" {
  cluster_identifier          = "example"
  master_username             = "dbowner"
  manage_master_user_password = true
  storage_encrypted           = true
  backup_retention_period     = 35
  skip_final_snapshot         = true
}
