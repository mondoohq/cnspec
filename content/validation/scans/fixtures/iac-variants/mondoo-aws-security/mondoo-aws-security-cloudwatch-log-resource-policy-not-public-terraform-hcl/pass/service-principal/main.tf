# Compliant: the policy names a service principal.
resource "aws_cloudwatch_log_resource_policy" "pass_example" {
  policy_name = "example"

  policy_document = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "route53.amazonaws.com" }
      Action    = ["logs:PutLogEvents"]
      Resource  = "*"
    }]
  })
}
