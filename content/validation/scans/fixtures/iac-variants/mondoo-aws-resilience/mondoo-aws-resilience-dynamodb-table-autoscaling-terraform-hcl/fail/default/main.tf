resource "aws_dynamodb_table" "example" {
  name           = "orders"
  hash_key       = "OrderId"
  read_capacity  = 5
  write_capacity = 5

  attribute {
    name = "OrderId"
    type = "S"
  }

  point_in_time_recovery {
    enabled = true
  }
}
