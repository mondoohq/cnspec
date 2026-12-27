resource "aws_cloudwatch_event_bus_policy" "orders" {
  event_bus_name = "orders"
  policy = <<-EOT
    {
      "Version": "2012-10-17",
      "Statement": [{
        "Sid": "PutEvents",
        "Effect": "Allow",
        "Principal": { "AWS": "arn:aws:iam::111122223333:root" },
        "Action": "events:PutEvents",
        "Resource": "arn:aws:events:eu-central-1:*:event-bus/orders"
      }]
    }
  EOT
}
