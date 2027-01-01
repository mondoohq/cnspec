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

resource "aws_iam_role_policy_attachments_exclusive" "inference_client" {
  role_name   = aws_iam_role.inference_client.name
  policy_arns = ["arn:aws:iam::aws:policy/AmazonSageMakerFullAccess"]
}
