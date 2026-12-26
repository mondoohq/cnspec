# Non-compliant: everyone may write log events.
resource "aws_cloudwatch_log_resource_policy" "fail_example" {
  policy_name = "example"

  policy_document = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = "*"
      Action    = ["logs:PutLogEvents"]
      Resource  = "*"
    }]
  })
}
