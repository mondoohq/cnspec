resource "aws_iam_policy" "example" {
  name   = "marketplace"
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid = "MarketplaceAllow"
      Effect = "Allow"
      Action = "aws-marketplace:Subscribe"
      Resource = "*"
      Condition = {
        "ForAnyValue:StringEquals" = {
          "aws-marketplace:ProductId" = ["prod-exampleexample"]
        }
      }
    }]
  })
}
