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

resource "aws_iam_policy" "agent_caller" {
  name = "agent-caller"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["bedrock-agentcore:InvokeAgentRuntime"]
      Resource = "arn:aws:bedrock-agentcore:eu-central-1:111122223333:runtime/support_agent-a1b2c3d4e5"
    }]
  })
}

resource "aws_iam_role_policy_attachment" "agent_caller" {
  role       = aws_iam_role.agent_caller.name
  policy_arn = aws_iam_policy.agent_caller.arn
}
