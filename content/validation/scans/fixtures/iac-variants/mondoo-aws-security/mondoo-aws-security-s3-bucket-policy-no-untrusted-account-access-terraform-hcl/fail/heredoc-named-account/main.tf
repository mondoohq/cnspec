resource "aws_s3_bucket" "reports" {
  bucket = "example-reports"
}

resource "aws_s3_bucket_policy" "reports" {
  bucket = aws_s3_bucket.reports.id
  policy = <<-EOT
    {
      "Version": "2012-10-17",
      "Statement": [{
        "Sid": "ReadReports",
        "Effect": "Allow",
        "Principal": { "AWS": ["arn:aws:iam::111122223333:role/reporting"] },
        "Action": "s3:GetObject",
        "Resource": "arn:aws:s3:::example-reports/*"
      }]
    }
  EOT
}
