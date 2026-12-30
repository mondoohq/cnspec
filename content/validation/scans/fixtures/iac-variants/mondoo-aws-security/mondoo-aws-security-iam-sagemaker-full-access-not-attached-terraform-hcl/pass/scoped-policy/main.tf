resource "aws_iam_role" "inference_client" {
  name = "inference-client"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "lambda.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_policy" "inference_client" {
  name = "inference-client"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["sagemaker:InvokeEndpoint"]
      Resource = "arn:aws:sagemaker:eu-central-1:111122223333:endpoint/churn-model"
    }]
  })
}

resource "aws_iam_role_policy_attachment" "inference_client" {
  role       = aws_iam_role.inference_client.name
  policy_arn = aws_iam_policy.inference_client.arn
}
