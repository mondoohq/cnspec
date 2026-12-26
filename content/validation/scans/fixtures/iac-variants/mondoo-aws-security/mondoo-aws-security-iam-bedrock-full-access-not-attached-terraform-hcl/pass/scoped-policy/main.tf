resource "aws_iam_role" "chat_app" {
  name = "chat-app"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "lambda.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_policy" "chat_app" {
  name = "chat-app"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"]
      Resource = "arn:aws:bedrock:eu-central-1::foundation-model/anthropic.claude-sonnet-4-5-20250929-v1:0"
    }]
  })
}

resource "aws_iam_role_policy_attachment" "chat_app" {
  role       = aws_iam_role.chat_app.name
  policy_arn = aws_iam_policy.chat_app.arn
}
