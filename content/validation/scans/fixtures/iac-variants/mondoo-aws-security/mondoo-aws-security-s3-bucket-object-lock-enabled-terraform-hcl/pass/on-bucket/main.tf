resource "aws_s3_bucket" "data" {
  bucket = "example-data"
  object_lock_enabled = true
}
