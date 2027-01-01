resource "aws_iam_policy" "example" {
  name   = "marketplace"
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid = "ReadSubscriptions"
      Effect = "Allow"
      Action = ["aws-marketplace:ViewSubscriptions"]
      Resource = "*"
    }]
  })
}
