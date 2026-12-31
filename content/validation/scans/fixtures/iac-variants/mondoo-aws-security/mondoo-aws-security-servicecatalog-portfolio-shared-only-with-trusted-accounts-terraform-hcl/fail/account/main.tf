resource "aws_servicecatalog_portfolio" "example" {
  name          = "example"
  description   = "Approved products"
  provider_name = "Platform team"
}

resource "aws_servicecatalog_portfolio_share" "example" {
  portfolio_id = aws_servicecatalog_portfolio.example.id
  type         = "ACCOUNT"
  principal_id = "111122223333"
}
