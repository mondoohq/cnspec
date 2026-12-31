resource "aws_cognito_user_pool" "example" {
  name                = "example"
  deletion_protection = "INACTIVE"
}
