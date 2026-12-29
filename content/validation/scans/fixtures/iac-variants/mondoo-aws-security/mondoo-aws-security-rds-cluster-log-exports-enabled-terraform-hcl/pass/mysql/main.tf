resource "aws_rds_cluster" "example" {
  cluster_identifier              = "example"
  engine                          = "aurora-mysql"
  master_username                 = "dbowner"
  manage_master_user_password     = true
  storage_encrypted               = true
  enabled_cloudwatch_logs_exports = ["audit", "error"]
  skip_final_snapshot             = true
}
