resource "aws_iam_policy" "invoke" {
  name = "invoke"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"]
        Resource = "arn:aws:bedrock:eu-central-1::foundation-model/anthropic.claude-sonnet-4-5-20250929-v1:0"
        Condition = { StringEquals = { "bedrock:GuardrailIdentifier" = "arn:aws:bedrock:eu-central-1:111122223333:guardrail/a1b2c3d4e5f6:1" } }
      },
    ]
  })
}
