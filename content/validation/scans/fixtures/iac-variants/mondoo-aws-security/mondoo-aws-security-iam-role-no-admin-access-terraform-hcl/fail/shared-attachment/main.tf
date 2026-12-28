resource "aws_iam_role" "deployer" {
  name = "deployer"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = { Service = "codebuild.amazonaws.com" }
      Action    = "sts:AssumeRole"
    }]
  })
}

resource "aws_iam_policy_attachment" "deployer" {
  name       = "deployer"
  roles      = [aws_iam_role.deployer.name]
  policy_arn = "arn:aws:iam::aws:policy/AdministratorAccess"
}
