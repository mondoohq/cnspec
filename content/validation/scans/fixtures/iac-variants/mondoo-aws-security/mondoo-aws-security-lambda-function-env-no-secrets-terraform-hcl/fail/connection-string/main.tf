# Non-compliant: a connection string embeds a user name and password.

resource "aws_lambda_function" "fail_example" {
  function_name = "example"
  role          = "arn:aws:iam::111122223333:role/lambda"
  handler       = "index.handler"
  runtime       = "python3.13"
  filename      = "function.zip"

  environment {
    variables = {
      DATABASE_URL = "postgres://app:example@db.example.com:5432/app"
    }
  }
}
