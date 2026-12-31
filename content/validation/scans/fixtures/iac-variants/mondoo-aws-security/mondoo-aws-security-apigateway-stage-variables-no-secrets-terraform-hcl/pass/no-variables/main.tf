# Compliant: the stage has no stage variables.

resource "aws_api_gateway_stage" "pass_example" {
  rest_api_id   = "a1b2c3d4e5"
  deployment_id = "abc123"
  stage_name    = "prod"
}
