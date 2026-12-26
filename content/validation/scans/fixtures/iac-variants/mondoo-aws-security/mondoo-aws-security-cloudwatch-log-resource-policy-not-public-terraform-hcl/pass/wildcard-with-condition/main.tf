# Compliant: the wildcard principal is restricted to the account by a condition.
resource "aws_cloudwatch_log_resource_policy" "pass_example" {
  policy_name = "example"

  policy_document = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = "*"
      Action    = ["logs:PutLogEvents"]
      Resource  = "*"
      Condition = {
        StringEquals = { "aws:SourceAccount" = "111122223333" }
      }
    }]
  })
}
