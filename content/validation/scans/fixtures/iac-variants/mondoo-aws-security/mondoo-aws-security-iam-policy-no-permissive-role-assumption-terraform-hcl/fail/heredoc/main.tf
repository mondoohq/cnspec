resource "aws_iam_role_policy" "deployer" {
  name = "assume-any"
  role = "deployer"

  policy = <<-EOT
    {
      "Version": "2012-10-17",
      "Statement": [
        {
          "Effect": "Allow",
          "Action": ["sts:*"],
          "Resource": "*"
        }
      ]
    }
  EOT
}
