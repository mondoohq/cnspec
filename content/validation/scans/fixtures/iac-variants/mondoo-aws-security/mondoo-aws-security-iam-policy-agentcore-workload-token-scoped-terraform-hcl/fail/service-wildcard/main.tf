resource "aws_iam_policy" "agent" {
  name = "agent"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = "bedrock-agentcore:*"
        Resource = "arn:aws:bedrock-agentcore:*:111122223333:*"
      },
    ]
  })
}
