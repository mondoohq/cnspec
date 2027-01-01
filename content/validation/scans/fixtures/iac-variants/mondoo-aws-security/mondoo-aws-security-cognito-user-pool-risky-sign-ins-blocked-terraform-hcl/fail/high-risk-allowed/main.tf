resource "aws_cognito_user_pool" "example" {
  name           = "example"
  user_pool_tier = "PLUS"

  user_pool_add_ons {
    advanced_security_mode = "ENFORCED"
  }
}

resource "aws_cognito_risk_configuration" "example" {
  user_pool_id = aws_cognito_user_pool.example.id

  account_takeover_risk_configuration {
    actions {
      high_action {
        event_action = "NO_ACTION"
        notify       = false
      }

      medium_action {
        event_action = "BLOCK"
        notify       = false
      }

      low_action {
        event_action = "BLOCK"
        notify       = false
      }
    }
  }
}
