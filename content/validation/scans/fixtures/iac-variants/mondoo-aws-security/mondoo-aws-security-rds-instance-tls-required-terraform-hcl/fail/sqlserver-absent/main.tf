resource "aws_db_parameter_group" "example" {
  name   = "example"
  family = "sqlserver-se-15.0"
}
