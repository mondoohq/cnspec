# Non-compliant: a password is passed as a plaintext environment variable.

resource "aws_lambda_function" "fail_example" {
  function_name = "example"
  role          = "arn:aws:iam::111122223333:role/lambda"
  handler       = "index.handler"
  runtime       = "python3.13"
  filename      = "function.zip"

  environment {
    variables = {
      DB_PASSWORD = "correct-horse-battery"
      LOG_LEVEL = "info"
    }
  }
}
