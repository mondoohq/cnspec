resource "aws_iam_policy" "example" {
  name   = "marketplace"
  policy = <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "MarketplaceAllow",
      "Effect": "Allow",
      "Action": "aws-marketplace:*",
      "Resource": "*"
    },
    {
      "Sid": "MarketplaceDeny",
      "Effect": "Deny",
      "Action": "aws-marketplace:Subscribe",
      "Resource": "*"
    }
  ]
}
EOF
}
