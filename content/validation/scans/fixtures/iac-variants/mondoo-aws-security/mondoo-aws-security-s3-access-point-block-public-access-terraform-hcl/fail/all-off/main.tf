# Non-compliant: every block public access setting is off.
resource "aws_s3_access_point" "fail_example" {
  bucket = "example-bucket"
  name   = "example"

  public_access_block_configuration {
    block_public_acls       = false
    block_public_policy     = false
    ignore_public_acls      = false
    restrict_public_buckets = false
  }
}
