# Compliant: access is granted to a named account.
resource "aws_glue_resource_policy" "pass_example" {

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { AWS = "arn:aws:iam::444455556666:root" }
      Action    = ["glue:GetTables"]
      Resource  = "*"
    }]
  })
}
