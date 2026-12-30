data "azurerm_subscription" "current" {}

resource "azurerm_monitor_activity_log_alert" "service_health" {
  name                = "example-service-health"
  resource_group_name = azurerm_resource_group.example.name
  location            = "global"
  scopes              = [data.azurerm_subscription.current.id]

  criteria {
    category = "ServiceHealth"
  }
}
