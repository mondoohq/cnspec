resource "aws_rds_global_cluster" "example" {
  global_cluster_identifier = "example"
  engine                    = "aurora-mysql"
}

resource "aws_rds_cluster" "example" {
  cluster_identifier          = "example"
  engine                      = "aurora-mysql"
  master_username             = "dbowner"
  manage_master_user_password = true
  storage_encrypted           = true
  skip_final_snapshot         = true
  global_cluster_identifier   = aws_rds_global_cluster.example.id
}
