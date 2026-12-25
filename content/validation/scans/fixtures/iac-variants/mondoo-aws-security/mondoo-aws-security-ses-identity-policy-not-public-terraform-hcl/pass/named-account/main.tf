# Compliant: sending is delegated to a named account.
resource "aws_ses_identity_policy" "pass_example" {
  identity = "example.com"
  name     = "delegate-sending"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { AWS = "arn:aws:iam::444455556666:root" }
      Action    = ["ses:SendEmail"]
      Resource  = "*"
    }]
  })
}
