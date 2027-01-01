resource "aws_athena_workgroup" "example" {
  name = "example"
  state = "DISABLED"
}
