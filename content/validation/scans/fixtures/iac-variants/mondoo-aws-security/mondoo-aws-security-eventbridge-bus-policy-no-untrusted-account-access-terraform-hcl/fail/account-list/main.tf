resource "aws_cloudwatch_event_bus_policy" "orders" {
  event_bus_name = "orders"
  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "PutEvents"
      Effect    = "Allow"
      Principal = { AWS = ["111122223333", "arn:aws:iam::444455556666:role/publisher"] }
      Action    = "events:PutEvents"
      Resource  = "arn:aws:events:eu-central-1:*:event-bus/orders"
    }]
  })
}
