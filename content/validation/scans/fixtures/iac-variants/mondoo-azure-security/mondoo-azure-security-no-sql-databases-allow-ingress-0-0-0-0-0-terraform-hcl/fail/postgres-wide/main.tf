resource "azurerm_postgresql_flexible_server_firewall_rule" "wide" {
  name             = "wide"
  server_id        = "example"
  start_ip_address = "1.0.0.0"
  end_ip_address   = "255.255.255.255"
}
