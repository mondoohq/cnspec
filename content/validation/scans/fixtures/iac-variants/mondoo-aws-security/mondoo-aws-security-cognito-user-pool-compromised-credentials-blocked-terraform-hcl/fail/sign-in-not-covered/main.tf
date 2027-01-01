resource "aws_cognito_user_pool" "example" {
  name           = "example"
  user_pool_tier = "PLUS"

  user_pool_add_ons {
    advanced_security_mode = "ENFORCED"
  }
}

resource "aws_cognito_risk_configuration" "example" {
  user_pool_id = aws_cognito_user_pool.example.id

  compromised_credentials_risk_configuration {
    event_filter = ["SIGN_UP"]

    actions {
      event_action = "BLOCK"
    }
  }
}
