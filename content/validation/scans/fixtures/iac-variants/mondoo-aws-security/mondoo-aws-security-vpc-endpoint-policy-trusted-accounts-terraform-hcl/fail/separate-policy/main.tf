resource "aws_vpc_endpoint_policy" "example" {
  vpc_endpoint_id = "vpce-0123456789abcdef0"

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect    = "Allow"
        Principal = { AWS = "arn:aws:iam::444455556666:root" }
        Action    = "s3:GetObject"
        Resource  = "arn:aws:s3:::example-bucket/*"
      }
    ]
  })
}
