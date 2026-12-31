resource "aws_iam_policy" "deployer" {
  name = "assume-deploy-roles"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = "sts:AssumeRole"
      Resource = "arn:aws:iam::*:role/OrganizationAccountAccessRole"
    }]
  })
}
