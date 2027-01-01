resource "aws_apigatewayv2_stage" "example" {
  api_id      = "a1b2c3d4e5"
  name        = "prod"
  auto_deploy = true
}
