variable "office_ip" {
  type = string
}

resource "azurerm_mssql_firewall_rule" "wide" {
  name             = "wide"
  server_id        = "example"
  start_ip_address = var.office_ip
  end_ip_address   = "203.0.113.20"
}
