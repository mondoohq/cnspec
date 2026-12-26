# Compliant: the block is omitted and every setting defaults to true.
resource "aws_s3_access_point" "pass_example" {
  bucket = "example-bucket"
  name   = "example"
}
