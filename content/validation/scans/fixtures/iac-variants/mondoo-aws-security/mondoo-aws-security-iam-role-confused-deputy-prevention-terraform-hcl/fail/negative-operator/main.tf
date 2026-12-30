resource "aws_iam_role" "example" {
  name               = "example"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect = "Allow"
      Principal = {
        Service = "scheduler.amazonaws.com"
      }
      Action = "sts:AssumeRole"
      Condition = {
        StringNotEquals = {
          "aws:SourceAccount" = "123456789012"
        }
      }
    }]
  })
}
