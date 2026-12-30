resource "aws_lambda_function" "example" {
  function_name = "example"
  role          = "arn:aws:iam::123456789012:role/example"
  handler       = "index.handler"
  runtime       = "nodejs22.x"
  filename      = "function.zip"
}
