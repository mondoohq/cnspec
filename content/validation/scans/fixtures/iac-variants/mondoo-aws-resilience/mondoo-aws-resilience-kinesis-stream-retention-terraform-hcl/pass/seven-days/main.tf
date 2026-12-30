resource "aws_kinesis_stream" "orders" {
  name             = "orders"
  retention_period = 168

  stream_mode_details {
    stream_mode = "ON_DEMAND"
  }
}
