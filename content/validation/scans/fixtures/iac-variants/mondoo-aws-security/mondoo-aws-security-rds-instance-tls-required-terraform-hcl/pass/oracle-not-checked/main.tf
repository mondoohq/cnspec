resource "aws_db_parameter_group" "example" {
  name   = "example"
  family = "oracle-ee-19"

  parameter {
    name  = "open_cursors"
    value = "300"
  }
}
