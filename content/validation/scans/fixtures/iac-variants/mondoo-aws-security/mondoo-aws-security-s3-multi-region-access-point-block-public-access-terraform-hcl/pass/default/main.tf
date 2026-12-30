resource "aws_s3_bucket" "example" {
  bucket = "example-bucket"
}

resource "aws_s3control_multi_region_access_point" "example" {
  details {
    name = "example"

    region {
      bucket = aws_s3_bucket.example.id
    }
  }
}
