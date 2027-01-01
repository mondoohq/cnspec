# Non-compliant: public access point policies are not blocked.
resource "aws_s3_access_point" "fail_example" {
  bucket = "example-bucket"
  name   = "example"

  public_access_block_configuration {
    block_public_acls       = true
    block_public_policy     = false
    ignore_public_acls      = true
    restrict_public_buckets = true
  }
}
