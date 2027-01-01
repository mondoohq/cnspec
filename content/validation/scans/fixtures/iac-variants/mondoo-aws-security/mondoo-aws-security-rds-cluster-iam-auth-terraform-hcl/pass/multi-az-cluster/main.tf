resource "aws_rds_cluster" "example" {
  cluster_identifier                  = "example"
  engine                              = "mysql"
  db_cluster_instance_class           = "db.m6gd.large"
  storage_type                        = "io1"
  allocated_storage                   = 100
  iops                                = 1000
  master_username                     = "dbowner"
  iam_database_authentication_enabled = true
  manage_master_user_password         = true
  storage_encrypted                   = true
  skip_final_snapshot                 = true
}
