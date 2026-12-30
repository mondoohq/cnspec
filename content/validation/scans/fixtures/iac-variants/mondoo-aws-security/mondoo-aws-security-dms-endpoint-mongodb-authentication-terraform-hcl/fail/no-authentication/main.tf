resource "aws_dms_endpoint" "example" {
  endpoint_id   = "orders-mongodb"
  endpoint_type = "source"
  engine_name   = "mongodb"
  server_name   = "mongodb.example.com"
  port          = 27017
  database_name = "orders"
  ssl_mode      = "require"

  mongodb_settings {
    auth_type   = "no"
    auth_source = "admin"
  }
}
