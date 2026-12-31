resource "aws_s3_bucket" "data" {
  bucket = "example-data"
}

resource "aws_s3_bucket_notification" "data" {
  bucket = aws_s3_bucket.data.id

  topic {
    topic_arn = "arn:aws:sns:us-east-1:123456789012:bucket-events"
    events    = ["s3:ObjectRemoved:*"]
  }
}
