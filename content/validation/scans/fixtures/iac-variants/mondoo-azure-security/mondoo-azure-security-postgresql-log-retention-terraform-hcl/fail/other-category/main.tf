resource "azurerm_postgresql_flexible_server" "example" {
  name                = "example-postgres"
  resource_group_name = "example"
  location            = "westeurope"
  version             = "16"
  sku_name            = "GP_Standard_D2ds_v5"
  zone                = "1"
}

resource "azurerm_monitor_diagnostic_setting" "postgres" {
  name                       = "postgres-logs"
  target_resource_id         = azurerm_postgresql_flexible_server.example.id
  log_analytics_workspace_id = azurerm_log_analytics_workspace.example.id

  enabled_log {
    category = "PostgreSQLFlexSessions"
  }
}
