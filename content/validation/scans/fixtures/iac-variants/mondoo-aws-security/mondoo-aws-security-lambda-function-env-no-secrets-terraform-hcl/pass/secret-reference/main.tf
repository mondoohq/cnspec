# Compliant: the function receives the ARN of a secret, not its value.

resource "aws_lambda_function" "pass_example" {
  function_name = "example"
  role          = "arn:aws:iam::111122223333:role/lambda"
  handler       = "index.handler"
  runtime       = "python3.13"
  filename      = "function.zip"

  environment {
    variables = {
      DB_SECRET_ARN = "arn:aws:secretsmanager:us-east-1:111122223333:secret:example/db-AbCdEf"
      LOG_LEVEL = "info"
    }
  }
}
