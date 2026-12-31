resource "aws_db_instance" "example" {
  identifier                  = "example"
  engine                      = "postgres"
  instance_class              = "db.t4g.medium"
  allocated_storage           = 50
  username                    = "dbowner"
  manage_master_user_password = true
  storage_encrypted           = true
  monitoring_interval         = 0
  skip_final_snapshot         = true
}
