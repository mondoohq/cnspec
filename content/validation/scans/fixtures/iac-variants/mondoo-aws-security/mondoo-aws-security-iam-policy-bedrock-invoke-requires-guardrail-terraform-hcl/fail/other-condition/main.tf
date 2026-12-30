resource "aws_iam_policy" "invoke" {
  name = "invoke"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = "bedrock:InvokeModel"
        Resource = "arn:aws:bedrock:eu-central-1::foundation-model/anthropic.claude-sonnet-4-5-20250929-v1:0"
        Condition = { StringEquals = { "aws:RequestedRegion" = "eu-central-1" } }
      },
    ]
  })
}
