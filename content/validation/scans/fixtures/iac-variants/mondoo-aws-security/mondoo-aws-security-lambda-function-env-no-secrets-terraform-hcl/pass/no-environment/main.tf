# Compliant: the function has no environment variables.

resource "aws_lambda_function" "pass_example" {
  function_name = "example"
  role          = "arn:aws:iam::111122223333:role/lambda"
  handler       = "index.handler"
  runtime       = "python3.13"
  filename      = "function.zip"
}
