resource "aws_iam_role" "example" {
  name               = "CloudWatch-CrossAccountSharingRole"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect = "Allow"
      Principal = {
        AWS = ["arn:aws:iam::111122223333:root"]
      }
      Action = "sts:AssumeRole"
    }]
  })
}
