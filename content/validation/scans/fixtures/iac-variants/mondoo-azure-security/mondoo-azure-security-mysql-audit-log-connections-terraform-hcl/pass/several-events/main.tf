resource "azurerm_mysql_flexible_server" "example" {
  name                = "example-mysql"
  resource_group_name = "example"
  location            = "westeurope"
  sku_name            = "GP_Standard_D2ds_v4"
  zone                = "1"
}

resource "azurerm_mysql_flexible_server_configuration" "audit_log_enabled" {
  name                = "audit_log_enabled"
  resource_group_name = "example"
  server_name         = azurerm_mysql_flexible_server.example.name
  value               = "ON"
}

resource "azurerm_mysql_flexible_server_configuration" "audit_log_events" {
  name                = "audit_log_events"
  resource_group_name = "example"
  server_name         = azurerm_mysql_flexible_server.example.name
  value               = "ADMIN,CONNECTION_V2,DCL"
}
