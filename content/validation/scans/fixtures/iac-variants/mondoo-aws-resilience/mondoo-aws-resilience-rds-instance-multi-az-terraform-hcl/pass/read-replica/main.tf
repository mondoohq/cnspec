resource "aws_db_instance" "example" {
  identifier                  = "example"
  engine                      = "postgres"
  instance_class              = "db.t4g.medium"
  allocated_storage           = 50
  username                    = "dbowner"
  manage_master_user_password = true
  storage_encrypted           = true
  multi_az                    = true
  skip_final_snapshot         = true
}

resource "aws_db_instance" "replica" {
  identifier          = "example-replica"
  instance_class      = "db.t4g.medium"
  replicate_source_db = aws_db_instance.example.identifier
  skip_final_snapshot = true
}
