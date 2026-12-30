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

resource "aws_iam_role_policy_attachments_exclusive" "chat_app" {
  role_name   = aws_iam_role.chat_app.name
  policy_arns = ["arn:aws:iam::aws:policy/AmazonBedrockFullAccess"]
}
