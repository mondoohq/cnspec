resource "aws_db_instance" "example" {
  identifier                  = "example"
  engine                      = "postgres"
  instance_class              = "db.t4g.medium"
  allocated_storage           = 50
  username                    = "dbowner"
  port                        = 5432
  manage_master_user_password = true
  storage_encrypted           = true
  skip_final_snapshot         = true
}

resource "aws_rds_cluster" "example" {
  cluster_identifier          = "example"
  engine                      = "aurora-postgresql"
  master_username             = "dbowner"
  port                        = 6033
  manage_master_user_password = true
  storage_encrypted           = true
  skip_final_snapshot         = true
}
