resource "aws_rds_cluster" "example" {
  cluster_identifier          = "example"
  engine                      = "aurora-mysql"
  master_username             = "dbowner"
  manage_master_user_password = true
  storage_encrypted           = true
  backtrack_window            = 86400
  skip_final_snapshot         = true
}
