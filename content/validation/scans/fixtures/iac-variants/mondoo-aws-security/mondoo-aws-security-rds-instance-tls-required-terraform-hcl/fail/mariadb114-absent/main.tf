resource "aws_db_parameter_group" "example" {
  name   = "example"
  family = "mariadb11.4"
}
