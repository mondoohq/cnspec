# Non-compliant: a backend API key is stored as a stage variable.

resource "aws_api_gateway_stage" "fail_example" {
  rest_api_id   = "a1b2c3d4e5"
  deployment_id = "abc123"
  stage_name    = "prod"

  variables = {
    backendApiKey = "example-backend-api-key"
  }
}
