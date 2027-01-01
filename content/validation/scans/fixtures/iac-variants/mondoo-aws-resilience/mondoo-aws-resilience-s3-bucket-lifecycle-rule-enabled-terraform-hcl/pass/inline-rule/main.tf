resource "aws_s3_bucket" "data" {
  bucket = "example-data"

  lifecycle_rule {
    enabled                                = true
    abort_incomplete_multipart_upload_days = 7
  }
}
