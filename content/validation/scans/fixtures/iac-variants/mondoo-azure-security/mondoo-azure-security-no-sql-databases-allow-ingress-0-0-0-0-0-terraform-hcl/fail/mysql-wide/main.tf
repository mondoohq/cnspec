resource "azurerm_mysql_flexible_server_firewall_rule" "wide" {
  name             = "wide"
  resource_group_name = "example"
  server_name      = "example"
  start_ip_address = "1.0.0.0"
  end_ip_address   = "255.255.255.255"
}
