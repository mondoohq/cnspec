# Compliant: the stage variables hold only routing values.

resource "aws_api_gateway_stage" "pass_example" {
  rest_api_id   = "a1b2c3d4e5"
  deployment_id = "abc123"
  stage_name    = "prod"

  variables = {
    lambdaAlias = "live"
    backendHost = "internal.example.com"
  }
}
