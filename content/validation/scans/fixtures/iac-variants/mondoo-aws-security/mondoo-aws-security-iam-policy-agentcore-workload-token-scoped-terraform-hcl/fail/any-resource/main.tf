resource "aws_iam_policy" "agent" {
  name = "agent"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = ["bedrock-agentcore:GetWorkloadAccessToken", "bedrock-agentcore:GetWorkloadAccessTokenForUserId"]
        Resource = "*"
      },
    ]
  })
}
