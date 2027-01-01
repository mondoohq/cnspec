resource "aws_dms_endpoint" "example" {
  endpoint_id   = "orders-mongodb"
  endpoint_type = "source"
  engine_name   = "mongodb"
  server_name   = "mongodb.example.com"
  port          = 27017
  database_name = "orders"
  username      = "dms_reader"
  password      = var.mongodb_password
  ssl_mode      = "require"

  mongodb_settings {
    auth_type   = "password"
    auth_source = "admin"
  }
}
