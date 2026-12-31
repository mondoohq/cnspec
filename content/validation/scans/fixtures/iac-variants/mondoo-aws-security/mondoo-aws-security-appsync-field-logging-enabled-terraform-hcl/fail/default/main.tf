resource "aws_appsync_graphql_api" "example" {
  name                = "example"
  authentication_type = "AWS_IAM"
}
