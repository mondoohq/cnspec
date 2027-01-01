resource "aws_lambda_function_url" "example" {
  function_name      = "example"
  authorization_type = "AWS_IAM"
}
