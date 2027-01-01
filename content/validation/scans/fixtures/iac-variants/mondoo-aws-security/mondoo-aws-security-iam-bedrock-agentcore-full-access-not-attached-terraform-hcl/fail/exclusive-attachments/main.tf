resource "aws_iam_role" "agent_caller" {
  name = "agent-caller"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "lambda.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_role_policy_attachments_exclusive" "agent_caller" {
  role_name   = aws_iam_role.agent_caller.name
  policy_arns = ["arn:aws:iam::aws:policy/BedrockAgentCoreFullAccess"]
}
