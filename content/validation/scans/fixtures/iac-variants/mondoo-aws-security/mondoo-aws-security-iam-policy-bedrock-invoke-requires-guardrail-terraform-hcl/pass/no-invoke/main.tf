resource "aws_iam_policy" "invoke" {
  name = "invoke"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = ["bedrock:ListFoundationModels", "bedrock:GetGuardrail"]
        Resource = "*"
      },
    ]
  })
}
