resource "aws_iam_policy" "deployer" {
  name = "assume-deploy-roles"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = "sts:AssumeRole"
      Resource = ["arn:aws:iam::111122223333:role/deploy", "arn:aws:iam::444455556666:role/deploy"]
    }]
  })
}
