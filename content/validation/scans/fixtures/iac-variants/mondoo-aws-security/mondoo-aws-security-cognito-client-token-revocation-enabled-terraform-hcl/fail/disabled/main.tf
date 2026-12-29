resource "aws_cognito_user_pool" "example" {
  name = "example"
}

resource "aws_cognito_user_pool_client" "example" {
  name                    = "example"
  user_pool_id            = aws_cognito_user_pool.example.id
  enable_token_revocation = false
}
