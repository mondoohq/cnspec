resource "aws_db_parameter_group" "example" {
  name   = "example"
  family = "postgres16"

  parameter {
    name  = "log_connections"
    value = "1"
  }
}
