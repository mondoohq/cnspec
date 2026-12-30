resource "aws_db_parameter_group" "example" {
  name   = "example"
  family = "mysql9.7"

  parameter {
    name  = "require_secure_transport"
    value = "OFF"
  }
}
