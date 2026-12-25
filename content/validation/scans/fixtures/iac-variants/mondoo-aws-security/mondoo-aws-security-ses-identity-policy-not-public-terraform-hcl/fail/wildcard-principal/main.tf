# Non-compliant: every AWS account may send from the identity.
resource "aws_ses_identity_policy" "fail_example" {
  identity = "example.com"
  name     = "delegate-sending"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = "*"
      Action    = ["ses:SendEmail"]
      Resource  = "*"
    }]
  })
}
