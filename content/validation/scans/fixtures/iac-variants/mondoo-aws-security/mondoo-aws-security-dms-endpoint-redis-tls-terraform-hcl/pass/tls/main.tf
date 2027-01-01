resource "aws_dms_endpoint" "example" {
  endpoint_id   = "orders-redis"
  endpoint_type = "target"
  engine_name   = "redis"

  redis_settings {
    server_name           = "redis.example.com"
    port                  = 6379
    auth_type             = "auth-token"
    auth_password         = var.redis_token
    ssl_security_protocol = "ssl-encryption"
  }
}
