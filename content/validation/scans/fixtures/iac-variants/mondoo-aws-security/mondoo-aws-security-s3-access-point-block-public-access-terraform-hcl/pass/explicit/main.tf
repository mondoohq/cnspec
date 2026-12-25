# Compliant: all four block public access settings are on.
resource "aws_s3_access_point" "pass_example" {
  bucket = "example-bucket"
  name   = "example"

  public_access_block_configuration {
    block_public_acls       = true
    block_public_policy     = true
    ignore_public_acls      = true
    restrict_public_buckets = true
  }
}
