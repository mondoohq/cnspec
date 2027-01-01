resource "aws_db_parameter_group" "example" {
  name   = "example"
  family = "mariadb11.8"

  parameter {
    name  = "log_bin_trust_function_creators"
    value = "1"
  }
}
