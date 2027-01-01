resource "aws_appsync_graphql_api" "example" {
  name                = "example"
  authentication_type = "AWS_IAM"

  log_config {
    cloudwatch_logs_role_arn = "arn:aws:iam::123456789012:role/example-appsync-logs"
    field_log_level          = "ERROR"
    exclude_verbose_content  = true
  }
}
