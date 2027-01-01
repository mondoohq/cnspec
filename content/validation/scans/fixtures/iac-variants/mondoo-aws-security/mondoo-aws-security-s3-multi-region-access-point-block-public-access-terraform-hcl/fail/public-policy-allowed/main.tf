resource "aws_s3_bucket" "example" {
  bucket = "example-bucket"
}

resource "aws_s3control_multi_region_access_point" "example" {
  details {
    name = "example"

    public_access_block {
      block_public_acls       = true
      block_public_policy     = false
      ignore_public_acls      = true
      restrict_public_buckets = true
    }

    region {
      bucket = aws_s3_bucket.example.id
    }
  }
}
