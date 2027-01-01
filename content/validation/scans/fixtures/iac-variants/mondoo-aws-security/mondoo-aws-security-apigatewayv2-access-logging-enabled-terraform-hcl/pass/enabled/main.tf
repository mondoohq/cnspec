resource "aws_apigatewayv2_stage" "example" {
  api_id      = "a1b2c3d4e5"
  name        = "prod"
  auto_deploy = true

  access_log_settings {
    destination_arn = "arn:aws:logs:us-east-1:123456789012:log-group:/aws/apigateway/example"
    format          = "$context.requestId $context.identity.sourceIp $context.routeKey $context.status"
  }
}
