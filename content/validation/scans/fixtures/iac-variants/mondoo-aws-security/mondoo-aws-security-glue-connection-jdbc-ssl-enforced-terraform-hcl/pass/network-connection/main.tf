resource "aws_glue_connection" "example" {
  name            = "example"
  connection_type = "NETWORK"
}
