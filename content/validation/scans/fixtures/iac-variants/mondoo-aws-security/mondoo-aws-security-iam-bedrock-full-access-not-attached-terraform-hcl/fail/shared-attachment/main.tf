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

resource "aws_iam_policy_attachment" "chat_app" {
  name       = "chat-app"
  roles      = [aws_iam_role.chat_app.name]
  policy_arn = "arn:aws:iam::aws:policy/AmazonBedrockFullAccess"
}
