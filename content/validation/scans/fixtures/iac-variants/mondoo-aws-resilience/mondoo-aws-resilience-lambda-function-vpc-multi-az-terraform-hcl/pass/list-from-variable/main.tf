variable "subnet_ids" {
  type = list(string)
}

resource "aws_lambda_function" "example" {
  function_name = "example"
  role          = "arn:aws:iam::123456789012:role/example"
  handler       = "index.handler"
  runtime       = "nodejs22.x"
  filename      = "function.zip"

  vpc_config {
    subnet_ids         = var.subnet_ids
    security_group_ids = ["sg-0123456789abcdef0"]
  }
}
