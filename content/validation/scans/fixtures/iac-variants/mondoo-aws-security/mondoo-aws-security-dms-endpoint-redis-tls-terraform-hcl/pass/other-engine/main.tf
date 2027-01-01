resource "aws_dms_endpoint" "example" {
  endpoint_id   = "orders-mysql"
  endpoint_type = "source"
  engine_name   = "mysql"
  server_name   = "mysql.example.com"
  port          = 3306
  username      = "dms_reader"
  password      = var.mysql_password
}
