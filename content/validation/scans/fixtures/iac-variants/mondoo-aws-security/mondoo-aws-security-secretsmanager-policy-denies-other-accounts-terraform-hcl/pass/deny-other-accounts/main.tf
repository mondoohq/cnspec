resource "aws_secretsmanager_secret" "example" {
  name = "example"
}

resource "aws_secretsmanager_secret_policy" "example" {
  secret_arn = aws_secretsmanager_secret.example.arn
  policy     = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid = "ReadFromApplication"
      Effect = "Allow"
      Principal = {
        AWS = "arn:aws:iam::111122223333:role/application"
      }
      Action = "secretsmanager:GetSecretValue"
      Resource = "*"
    }, {
      Sid = "DenyOtherAccounts"
      Effect = "Deny"
      Principal = "*"
      Action = "secretsmanager:*"
      Resource = "*"
      Condition = {
        StringNotEquals = {
          "aws:PrincipalAccount" = "111122223333"
        }
      }
    }]
  })
}
