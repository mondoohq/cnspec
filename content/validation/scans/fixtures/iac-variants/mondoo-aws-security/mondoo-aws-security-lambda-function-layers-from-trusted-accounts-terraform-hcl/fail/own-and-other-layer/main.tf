resource "aws_iam_role" "worker" {
  name = "worker"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "lambda.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_lambda_layer_version" "shared" {
  layer_name          = "shared-libraries"
  filename            = "shared.zip"
  compatible_runtimes = ["python3.13"]
}

resource "aws_lambda_function" "worker" {
  function_name = "worker"
  role          = aws_iam_role.worker.arn
  runtime       = "python3.13"
  handler       = "app.handler"
  filename      = "worker.zip"
  layers        = [aws_lambda_layer_version.shared.arn, "arn:aws:lambda:eu-central-1:111122223333:layer:agent:12"]
}
